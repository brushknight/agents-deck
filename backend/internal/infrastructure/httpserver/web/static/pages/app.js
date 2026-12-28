// The dashboard's wiring: the state every page shares, each page with
// what it reads and the commands it may run, the routes, and the event
// streams. Every control calls the service's API (/v1 and /admin/v1,
// docs/protocol.md): the same calls the CLI makes. Plain DOM, no innerHTML:
// names and messages from the service are always text.
//
// App(browser): main.js, the one script that talks to the browser, hands
// in what the pages may not touch themselves:
//   inApp, appPost(action)       the app's own window, and asking it for something
//   hash(), go(address), replaceAddress(address), dropSearch(), openDashboard(), panelAsked()
//   loginLink(), arrive(path)    a login link's code and where it leads, and going on from it
//   read(key), write(key, value) what this browser remembers (localStorage)
//   copy(text)                   the clipboard
//   viewport(), dpr(), still(), visible()  the window: its size, pixel ratio,
//                                reduced motion, and whether it is shown
// It returns what main.js wires to the browser: route, refresh, fold,
// resize, menus (click, key), keydown, mapEsc, btPoll and start.

import { setSkew } from '../rules/clock.js';
import { devBoard } from '../rules/boards.js';
import { visibleLimits, limitsOf as limitsOfIn } from '../rules/limits.js';
import { SPOTS, bySlot as bySlotOf } from '../rules/deckPages.js';
import { hasProjects as hasProjectsIn } from '../rules/projectGroups.js';
import { tgBridgesOf, tgAgentIn, tgNameCapIn, tgEndedIn, tgChatKey, tgNeedsOf } from '../rules/telegram.js';
import { machineOf, cpuOf, cpuSecond } from '../rules/cpu.js';
import { swap } from '../atoms/dom.js';
import { projectFace } from '../atoms/sprite.js';
import { setFace as drawFace } from '../atoms/AgentFace.js';
import { BoardScreen } from '../atoms/BoardScreen.js';
import { ErrorBox } from '../molecules/ErrorBox.js';
import { SetupSteps } from '../molecules/SetupSteps.js';
import { menuClosers } from '../molecules/MenuButton.js';
import { MiniDeck } from '../organisms/MiniDeck.js';
import { CpuBanner } from '../organisms/CpuBanner.js';
import { TelegramNeedCard } from '../organisms/TelegramNeedCard.js';
import { TelegramHeldCard } from '../organisms/TelegramHeldCard.js';
import { AgentSidebar } from '../templates/AgentSidebar.js';
import { Shell } from './shell.js';
import { Router, Navigator } from './router.js';
import { BoardActions } from './boardActions.js';
import { HomePage } from './HomePage.js';
import { AgentPage } from './AgentPage.js';
import { Hatching } from './hatching.js';
import { KitPage } from './KitPage.js';
import { GeneralPage } from './GeneralPage.js';
import { UpdatesPage } from './UpdatesPage.js';
import { TroubleshootPage } from './TroubleshootPage.js';
import { AboutPage } from './AboutPage.js';
import { AgentsPage } from './AgentsPage.js';
import { StartPage } from './StartPage.js';
import { TelegramPage } from './TelegramPage.js';
import { NetworkPage } from './NetworkPage.js';
import { BoardsPage } from './BoardsPage.js';
import { BoardPage } from './BoardPage.js';
import { NewBoardPage } from './NewBoardPage.js';
import { FlashPage } from './FlashPage.js';
import { MapPage } from './MapPage.js';
import { MachinesPage } from './MachinesPage.js';
import { Viewing } from './viewing.js';
import * as queries from '../data/queries.js';
import * as commands from '../data/commands.js';
import { deckEvents, adminEvents } from '../data/events.js';
import { onClient, login } from '../data/client.js';

export function App(browser) {
  // The session's page key is kept by this browser for the dashboard's own
  // address (data/client.js sends it with every request).
  onClient({ key: () => browser.read('session.key'), keep: (key) => browser.write('session.key', key) });
  // Opened by a login link, the page first trades the link's code for a
  // session: it is asked for here, before anything reads, and every
  // request waits for it. start then goes on to the page the link leads to.
  const link = browser.loginLink();
  const signedIn = link ? login(link.code, link.next) : null;

  const S = {
    page: '', arg: '',
    system: null, settings: null, devices: null, ports: null, update: null, agents: null, live: null, diag: null, state: null,
    jobs: {},
    open: { wifi: '', rename: '' },
    nb: null, // the new-board flow
    confirmLoginOff: false,
    showReport: false,
    laterUpdate: '',
    errors: {},
    bt: null, btBoards: null, // Bluetooth on this computer, and the boards nearby
    btAdd: {}, // Bluetooth identifier -> the job adding that board
    file: {}, // fileTarget key -> installing a firmware file: {stage, name, size, up, error, version}
    btScope: {}, // Bluetooth identifier -> the scope picked before Add
    btFind: {}, // device id -> looking for that board over Bluetooth, to add it from its page
    mcp: null, // MCP tokens and where clients connect
    telegram: null, // the Telegram bridges (GET /admin/v1/telegram)
    tg: { step: 0, menu: '', confirm: null, relink: '', relinkChat: null, move: false, warn: '', addGroup: '', ask: null, focus: '', pick: '', all: false, here: null }, // Telegram: the page's flow, menu and confirms (relinkChat: the chat being linked; warn: the chat whose can't-see warning is open; addGroup: the bridge whose four steps show; ask: the open approve or deny; focus: the row Home's Review opens); here: the agent page's row
  };

  // ---- the shell: the menu, the frame, toasts, "session ended" (pages/shell.js) ---------------

  const shell = Shell({
    store: S,
    inApp: browser.inApp,
    remember: (on) => browser.write('settings.sidebar', on ? 'folded' : 'open'),
    page: (name) => router.page(name),
    readFailed: (e) => viewing.readFailed(e),
    viewed: () => viewing.name(),
  });
  const { frame, sidebar, toast, busy, load, loadAll, showSystem, setFolded } = shell;

  // ---- viewing another machine's deck (pages/viewing.js) --------------------------------------
  // The switcher in the menu, the password prompt and the banner. While a
  // view is open, the reads come from that machine, nothing can be changed
  // and this machine's own events are not drawn (the handlers below ask
  // viewing.on()).
  const viewing = Viewing({
    store: S, sidebar, frame, dialog: document.getElementById('view-dialog'), menu: document.getElementById('view-menu'), toast, busy,
    reload: () => nav.refresh(true),
    loadViews: () => load('views'),
  });

  const copied = async (text, what = 'Copied') => toast(await browser.copy(text) ? what : 'Couldn\'t copy: select it by hand', false);

  // draw, route and refresh are the router's (pages/router.js Navigator).
  function draw(...a) { return nav.draw(...a); }
  function refresh(...a) { return nav.refresh(...a); }

  // putJob keeps the newest news of a job: the event stream can tell that a
  // job ended before the answer that started it arrives.
  function putJob(j) {
    const old = S.jobs[j.id];
    if (old && old.state !== 'running' && j.state === 'running') return;
    S.jobs[j.id] = j;
  }

  const agentsList = () => S.state?.agents || [];
  const machine = () => machineOf(S.system);

  // ---- the CPU guard: when the computer is busy ------------------------------------------------

  // cpuRelease is Send them now: queued prompts go in although the computer
  // is busy, until it is calm again.
  const cpuRelease = (el) => busy(el, async () => {
    S.system.cpu = await commands.cpuRelease();
    showSystem(S.system);
    updateDeck();
  }, 'Sending the queued prompts');

  // cpuBlock: Home's banner while the computer is busy (organisms/CpuBanner.js).
  function cpuBlock() {
    const c = cpuOf(S.system);
    if (!c || !c.busy) return null;
    return CpuBanner({ cpu: c, agents: agentsList(), machine: machine(), onRelease: (el) => cpuRelease(el) }).el;
  }

  // ---- Home: the deck (pages/HomePage.js) ------------------------------------------------------
  // Home and Panel view are pages/HomePage.js. It gets what has been read
  // and the browser it may not touch itself: the window's size, the
  // address, and what this browser remembers for Home.

  // setFace: an agent's small face (atoms/AgentFace.js), with the burst of
  // an egg you are watching hatch (pages/hatching.js).
  const hatch = Hatching({
    visible: () => browser.visible(),
    toast: (msg, bad) => toast(msg, bad),
    after: async () => { await load('state'); updateDeck(); },
  });
  const hatchFx = (a) => hatch.fx(a);
  const setFace = (el, a, pose) => drawFace(el, a, pose, hatchFx(a));

  const HOME_PREF = 'settings.home';
  const bySlot = () => bySlotOf(agentsList());
  const hasProjects = () => hasProjectsIn(S.projects?.projects, agentsList());
  const limitsList = () => visibleLimits(S.state?.limits);
  const limitsOf = (a) => limitsOfIn(limitsList(), a);
  // a board's screen picture (atoms/BoardScreen.js), dark while it is offline.
  const devScreen = (d, size = '') => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;

  const home = HomePage({
    store: S,
    agents: agentsList,
    load: (what) => load(what),
    loadAll: (...names) => loadAll(...names),
    redraw: () => draw(true),
    updateDeck: () => updateDeck(),
    syncBar: () => syncBar(),
    fx: (a) => hatchFx(a),
    busy: (el, fn, okMsg) => busy(el, fn, okMsg),
    toast: (msg, bad) => toast(msg, bad),
    connected: () => shell.connected(),
    prefs: {
      read: () => { try { return JSON.parse(browser.read(HOME_PREF) || 'null'); } catch (e) { return null; } },
      write: (v) => browser.write(HOME_PREF, JSON.stringify(v)),
    },
    viewport: () => browser.viewport(),
    dropPanelAddress: () => browser.dropSearch(),
    cpu: { now: () => cpuOf(S.system), second: (c) => cpuSecond(c, machine()), block: () => cpuBlock() },
    boardScreen: (d, size) => devScreen(d, size),
    telegram: { needs: () => tgNeedsOf(S.telegram), needCard: (n) => tgNeedCard(n), heldCards: () => tgHeldCards() },
    projectFace: (p) => projectFace(p),
  });

  // updateDeck: the sidebar, an agent's page and Home follow the state.
  function updateDeck() {
    syncBar();
    if (S.page === 'agent') return updateAgent();
    home.update();
    return undefined;
  }

  // ---- an agent: its page, and the sidebar beside Home and the map ---------------------------
  //
  // One organism, AgentDetails: narrow in the sidebar (templates/AgentSidebar.js),
  // wide on the agent's page (pages/AgentPage.js), which hands both what they
  // draw an agent from. What stays here is the address.

  const agentPage = AgentPage({
    store: S,
    agents: agentsList,
    order: () => bySlot(),
    fx: (a) => hatchFx(a),
    see: (a) => hatch.see(a),
    machine: () => machine(),
    limits: (a) => limitsOf(a),
    load: (what) => load(what),
    reload: async () => { await load('state'); updateDeck(); },
    redraw: () => draw(true),
    syncBar: () => syncBar(),
    releaseQueue: () => cpuRelease(null),
    // From the page, its pet opens in the sidebar over Home.
    openPet: (a) => { if (S.page === 'agent') { agentBar.askPet(a.id); browser.go(`#home/${encodeURIComponent(a.id)}`); } else agentBar.openPet(true); },
    close: () => closeBar(),
    busy: (el, fn, okMsg) => busy(el, fn, okMsg),
    go: (hash) => browser.go(hash),
  });
  const updateAgent = () => agentPage.update();

  // barPage: the page the sidebar is open over (Home or the map), or '' when it is closed.
  const barPage = () => ((S.page === 'home' || S.page === 'map') && S.arg ? S.page : '');
  function closeBar() { const p = barPage(); if (p) browser.go(`#${p}`); }

  const agentBar = AgentSidebar({
    details: (a) => agentPage.detailsProps(a, false),
    fx: (a) => hatchFx(a),
    see: (a) => hatch.see(a),
    panel: () => !!S.panel,
    close: () => closeBar(),
    resync: () => syncBar(),
    fitDeck: (open) => fitDeck(open),
    fitPanel: () => fitPanel(),
  });

  // syncBar opens, fills or closes the sidebar for the page and the state.
  function syncBar() {
    const want = barPage() ? S.arg : '';
    const a = want ? agentsList().find((x) => x.id === want) : null;
    if (want && !a && S.state) { browser.replaceAddress(`#${S.page}`); S.arg = ''; } // it ended
    agentBar.sync(a);
  }

  // fitDeck: Home's deck keeps clear of the sidebar (pages/HomePage.js);
  // fitPanel: Panel view's screen fits the window.
  const fitDeck = (open) => home.fitDeck(open, () => agentBar.el().classList.contains('petv'));
  const fitPanel = () => home.fitPanel();
  const resize = () => { fitDeck(document.documentElement.classList.contains('barred')); fitPanel(); };

  // barStep: ← and → while the sidebar is open go to the agent before or after.
  function barStep(d) {
    const list = home.order();
    const i = list.findIndex((x) => x.id === S.arg);
    if (i < 0 || list.length < 2) return;
    browser.go(`#${barPage()}/${encodeURIComponent(list[(i + d + list.length) % list.length].id)}`);
  }

  // ---- start an agent, in a project -------------------------------------------------------------

  // The page itself is pages/StartPage.js; this is what it reads and does.
  // miniDeck: the deck in small, where the new agent lands (organisms/MiniDeck.js).
  const miniDeck = (page, cur, landing) => MiniDeck({ agents: agentsList(), page, current: cur, landing, fx: hatchFx }).el;
  const startPage = StartPage({ el: document.getElementById('start-body') });
  const startProps = () => ({
    arg: S.arg, projects: S.projects, accounts: S.agents?.accounts || [], live: S.live, spots: SPOTS,
    deckNow: agentsList, miniDeck, busy, toast, reload: loadAll, redraw: draw,
    go: (hash) => browser.go(hash),
  });

  // ---- installing the app update ---------------------------------------------------------------

  async function installApp(el) {
    const j = await busy(el, () => commands.updateApply());
    if (j?.id) { putJob(j); S.appJob = j.id; await load('update'); draw(true); }
  }

  // ---- General -----------------------------------------------------------------------------

  async function patchSettings(body, btnEl) {
    const r = await busy(btnEl, () => commands.settingsPatch(body));
    if (!r) return;
    S.settings = r.settings;
    if (r.message) toast(r.message);
    else if (r.restartNeeded) toast('Saved. It applies when the service restarts.');
    else toast('Saved');
    draw(true);
    return r;
  }

  // The page itself is pages/GeneralPage.js; this is what it reads and does.
  const generalPage = GeneralPage({ el: document.getElementById('general-body') });
  const generalProps = () => ({
    settings: S.settings, platform: S.system?.platform, agents: agentsList(), inApp: browser.inApp, confirmOff: S.confirmLoginOff,
    drawFace: setFace,
    onConfirmOff: (on, redraw = true) => { S.confirmLoginOff = on; if (redraw) draw(); },
    onPatch: patchSettings,
    onCli: (install, el) => busy(el, async () => {
      S.settings.cli = await commands.cliInstall(install);
      draw();
    }, install ? 'Installed the agentctl command' : 'Removed the agentctl command'),
    onOpenBrowser: () => { if (!browser.appPost('dashboard')) browser.openDashboard(); },
  });

  // ---- Agents ------------------------------------------------------------------------------

  // Folders you said aren't projects: this browser remembers them.
  let notProjects = [];
  try { notProjects = JSON.parse(browser.read('settings.notProjects') || '[]'); } catch (e) { notProjects = []; }

  // The page itself is pages/AgentsPage.js, with organisms/McpAccess.js and
  // CpuGuard.js; this is what it reads and does.
  const agentsPage = AgentsPage({ el: document.getElementById('agents-body') });
  const agentsProps = () => ({
    agents: S.agents, settings: S.settings, live: S.live, liveError: S.errors.live,
    projects: S.projects, projectsError: S.errors.projects, mcp: S.mcp, mcpError: S.errors.mcp, machines: S.machines,
    deck: agentsList(), cpu: S.system?.cpu, self: S.cpu, machine: machine(), platform: S.system?.platform,
    // Who uses the CPU the most: one ps every 30 s while the page shows it.
    readTop: () => {
      if (!S.cpuTopAt || Date.now() - S.cpuTopAt > 30000) {
        S.cpuTopAt = Date.now();
        queries.cpuTop().then((r) => { S.cpuTop = r?.top; if (S.page === 'agents') draw(false); }).catch(() => {});
      }
      return S.cpuTop;
    },
    notProjects,
    onNotProject: (cwd) => {
      notProjects = [...notProjects, cwd].slice(-100);
      browser.write('settings.notProjects', JSON.stringify(notProjects));
      draw(true);
    },
    drawFace: setFace, busy, toast, reload: loadAll, redraw: draw, copy: copied, patch: patchSettings,
    setSettings: (s) => { S.settings = s; },
    setCpu: (c) => { S.system.cpu = c; showSystem(S.system); },
  });

  // ---- the Boards pages (pages/boardActions.js: what their buttons do) ----------------------------

  const boards = BoardActions({
    store: S, busy, toast, load, loadAll, showSystem, draw, putJob, patch: patchSettings,
    go: (hash) => browser.go(hash),
  });
  const { boardsProps, boardProps, newBoardProps, flashProps, wifiForm, deviceAction, updateDevice } = boards;

  const boardsPage = BoardsPage({ el: document.getElementById('boards-body') });
  const boardPage = BoardPage({ el: document.getElementById('board-body') });
  // "Set up a new board" and a flash in progress share a section: its title
  // and its steps (settings.html).
  const setupSteps = SetupSteps({ el: document.querySelector('#nb-steps') });
  const newBoardPage = NewBoardPage({ el: document.getElementById('newboard-body'), heading: document.querySelector('#h-newboard'), steps: setupSteps });
  const flashPage = FlashPage({ el: document.getElementById('newboard-body'), heading: document.querySelector('#h-newboard'), steps: setupSteps });

  // ---- Network -------------------------------------------------------------------------------

  // The page itself is pages/NetworkPage.js; this is what it reads and does.
  const networkPage = NetworkPage({ el: document.getElementById('network-body') });
  const networkProps = () => ({
    settings: S.settings, devices: S.devices, bt: S.bt, openWifi: S.open.wifi, setOpenWifi: (id) => { S.open.wifi = id; },
    wifiForm, deviceAction, patch: patchSettings, setSettings: (s) => { S.settings = s; }, restart: restartService,
    busy, toast, reload: loadAll, redraw: draw,
  });

  async function restartService(btnEl) {
    const r = await busy(btnEl, () => commands.restart());
    if (r) {
      toast(r.message);
      setTimeout(() => refresh(true), 4000);
    }
  }

  // ---- Updates -------------------------------------------------------------------------------

  // The page itself is pages/UpdatesPage.js; this is what it reads and does.
  const updatesPage = UpdatesPage({ el: document.getElementById('updates-body') });
  function updatesProps() {
    const u = S.update;
    const job = S.jobs[u.job || S.appJob] || null;
    for (const j of S.jobList?.jobs || []) putJob(j);
    return {
      update: u, job, later: S.laterUpdate, devices: S.devices, jobs: S.jobs,
      onInstall: installApp,
      onLater: () => { S.laterUpdate = u.version; draw(); },
      onMode: async (v) => {
        const r = await patchSettings({ updates: v });
        if (r) { await load('update'); draw(); }
      },
      onCheck: (el) => busy(el, async () => {
        S.update = await commands.updateCheck();
        S.laterUpdate = '';
        draw();
      }, () => (S.update.state === 'none' ? 'Up to date' : `Found ${S.update.version}`)),
      onUpdateDevice: updateDevice,
    };
  }

  // ---- Troubleshoot ----------------------------------------------------------------------------

  // The page itself is pages/TroubleshootPage.js; this is what it reads and does.
  const troubleshootPage = TroubleshootPage({ el: document.getElementById('troubleshoot-body') });
  const troubleshootProps = () => ({
    diag: S.diag, system: S.system, connected: shell.connected(), showReport: S.showReport,
    onToggleReport: () => { S.showReport = !S.showReport; draw(); },
    onCopyReport: async (text) => {
      const ok = await browser.copy(text);
      toast(ok ? 'Copied the report' : 'Couldn\'t copy: use Show and copy it by hand', !ok);
    },
    onRestart: restartService,
    onOpenData: (el) => busy(el, () => commands.openDataFolder()),
  });

  // ---- About ----------------------------------------------------------------------------------

  // The page itself is pages/AboutPage.js; this is what it reads.
  const aboutPage = AboutPage({ el: document.getElementById('about-body') });
  const aboutProps = () => ({ system: S.system, update: S.update, agents: agentsList(), connected: shell.connected() });

  // ---- Machines: the workspace's machines (multi-node) ------------------------------------------

  // The page itself is pages/MachinesPage.js; this is what it reads and does.
  const machinesPage = MachinesPage({ el: document.getElementById('machines-body') });
  const machinesProps = () => ({
    arg: S.arg, machines: S.machines, settings: S.settings, system: S.system, agents: agentsList(),
    views: S.views, viewing: viewing.on(), viewsChanged: async () => { await Promise.all([load('machines'), load('views')]); viewing.draw(); },
    busy, toast, copy: copied, patch: patchSettings, redraw: draw,
    reload: async () => { await Promise.all([load('machines'), load('state')]); showMachines(); },
    go: (hash) => browser.go(hash),
  });

  // showMachines: Machines is in the menu where this machine can be in a
  // workspace (it has a network listener).
  const showMachines = () => sidebar.update({ shown: { machines: !!S.machines?.enabled } });

  // loadViews: who views this machine now, where it has a view password.
  const loadViews = () => (S.machines?.viewPassword?.set ? load('views') : Promise.resolve(S.views = null));

  // A machine came, went or has calls waiting (/v1/events machines): the
  // list is read again; Home's banners, the tiles and the page follow.
  async function machinesEvent() {
    await Promise.all([load('machines'), loadViews()]);
    viewing.draw();
    home.machinesChanged();
    showMachines();
    if (S.page === 'machines') draw(false);
    else if (S.page === 'home' && S.panel) home.updatePanel();
    else if (['home', 'agent'].includes(S.page)) updateDeck();
  }

  // ---- Map: every agent on one canvas -------------------------------------------------------------

  // The page itself is pages/MapPage.js (the map: organisms/AgentMap.js); this
  // is the browser it may not touch.
  const mapPage = MapPage({
    store: S,
    agents: agentsList,
    hasProjects: () => hasProjects(),
    fx: (a) => hatchFx(a),
    toast: (msg, bad) => toast(msg, bad),
    go: (hash) => browser.go(hash),
    onWall: (on) => { if (on && barPage() === 'map') closeBar(); },
    screen: {
      dpr: () => browser.dpr(),
      still: () => browser.still(),
    },
    prefs: {
      wallLight: () => browser.read('mapWallLight') === '1',
      setWallLight: (on) => browser.write('mapWallLight', on ? '1' : ''),
    },
  });

  // ---- Telegram: a bot of yours, linked to one agent ---------------------------------------------
  // The page itself is pages/TelegramPage.js; the names and states are in
  // rules/telegram.js. What stays here: S.tg (the flow, menus and confirms:
  // an agent's page and Home open the page at a step or a row), and what
  // Home shows.

  // The open Linked menu (molecules/MenuButton.js) is S.tg.menu: a click
  // elsewhere or Esc closes it (main.js listens).
  const menus = menuClosers({ getOpen: () => S.tg.menu, setOpen: (k) => { S.tg.menu = k; } });

  // tgNeedCard: something Telegram needs you for, as a Needs you card
  // (organisms/TelegramNeedCard.js); Review opens its row.
  const tgNeedCard = (n) => TelegramNeedCard({
    need: n,
    onReview: () => {
      S.tg.focus = n.c ? tgChatKey(n.b, n.c) : `alert:${n.x.key}`;
      browser.go('#telegram');
    },
  }).el;

  // tgHeldCards: Home's Ready for you: a bridge holding messages
  // (organisms/TelegramHeldCard.js).
  const tgHeldCards = () => tgBridgesOf(S.telegram).filter((b) => b.held).map((b) => TelegramHeldCard({
    bridge: b,
    agent: tgAgentIn(agentsList(), b.agent),
    ended: tgEndedIn(agentsList(), b),
    name: tgNameCapIn(agentsList(), S.telegram, b.agent),
    onLink: () => { Object.assign(S.tg, { relink: b.id, all: false, step: 0, confirm: null }); browser.go('#telegram'); },
  }).el);

  // The page itself; this is what it reads and does.
  const telegramPage = TelegramPage({ el: document.getElementById('telegram-body') });
  const telegramProps = () => ({
    telegram: S.telegram, error: S.errors.telegram, agents: agentsList(), ordered: bySlot(), flow: S.tg, machine: machine(),
    drawFace: setFace, busy, reload: loadAll, redraw: draw, copy: copied, retry: () => refresh(true),
  });

  // ---- pages and routing ------------------------------------------------------------------------

  // Every page, registered with the router (pages/router.js): where it draws,
  // what it reads first (needs) and what it shows when it can (extras).
  const router = Router({ frame, sidebar });
  const BOARD_READS = { needs: ['devices', 'ports', 'settings'], extras: ['bt', 'btBoards', 'jobList'] };
  router.add('home', home.route);
  router.add('map', mapPage.route);
  router.add('agent', agentPage.route);
  router.add('start', { body: 'start-body', view: startPage, props: startProps, needs: ['projects', 'agents', 'state', 'live'], nav: 'home', top: false, back: '#home' });
  router.add('general', { body: 'general-body', view: generalPage, props: generalProps, needs: ['settings'], still: true });
  router.add('agents', { body: 'agents-body', view: agentsPage, props: agentsProps, needs: ['agents', 'live', 'settings'], extras: ['mcp', 'projects', 'state', 'cpu', 'system', 'machines'] });
  router.add('telegram', { body: 'telegram-body', view: telegramPage, props: telegramProps, needs: ['state'], extras: ['telegram'] });
  router.add('boards', { body: 'boards-body', view: boardsPage, props: boardsProps, ...BOARD_READS });
  // A board on the network is under Network in the menu.
  router.add('board', {
    body: 'board-body', view: boardPage, props: boardProps, ...BOARD_READS,
    nav: (arg) => ((S.devices?.devices || []).find((x) => x.id === arg)?.kind === 'network' ? 'network' : 'boards'),
  });
  router.add('newboard', { body: 'newboard-body', view: newBoardPage, props: newBoardProps, needs: ['ports', 'devices'], nav: 'boards' });
  router.add('flash', { body: 'newboard-body', view: flashPage, props: flashProps, needs: ['devices', 'ports'], section: 'newboard', nav: 'boards' });
  router.add('machines', { body: 'machines-body', view: machinesPage, props: machinesProps, needs: ['machines'], extras: ['settings', 'state', 'system'] });
  router.add('network', { body: 'network-body', view: networkPage, props: networkProps, needs: ['settings', 'devices'], extras: ['bt'] });
  router.add('updates', { body: 'updates-body', view: updatesPage, props: updatesProps, needs: ['update', 'devices'], extras: ['jobList'] });
  router.add('troubleshoot', { body: 'troubleshoot-body', view: troubleshootPage, props: troubleshootProps, needs: ['diag', 'system'] });
  router.add('about', { body: 'about-body', view: aboutPage, props: aboutProps, needs: ['system', 'update', 'state'], still: true });
  router.add('kit', { body: 'kit-body', draw: () => KitPage().el, top: false, still: true });

  const nav = Navigator({
    store: S, router, frame,
    hash: () => browser.hash(),
    load, loadAll, showSystem, drawTop: () => shell.drawTop(),
    // A job read across a change of view is the other machine's: no job, no error.
    job: (id) => queries.job(id).catch((e) => { if (e.status === queries.STALE_VIEW) return undefined; throw e; }),
    render: (id, build, force) => swap(document.getElementById(id), build, force),
    errorBox: (message, onRetry) => ErrorBox({ message, onRetry }).el,
    views: { home, map: mapPage, agent: agentPage, agents: agentsPage, network: networkPage, start: startPage, machines: machinesPage, agentBar },
    updateDeck: () => updateDeck(),
    syncBar: () => syncBar(),
  });

  // ---- the deck's live state (data/events.js) -----------------------------------------------------

  // The service sends its whole state on every change (/v1/events); the
  // deck, an agent's page and the counts follow it, at most once a frame.
  let stateQueued = false;
  deckEvents.on('state', (state) => {
    if (viewing.on()) return; // another machine's deck is on screen: it is read, not pushed
    S.state = state;
    if (S.state?.server?.time) setSkew(Date.parse(S.state.server.time) - Date.now());
    if (stateQueued) return;
    stateQueued = true;
    requestAnimationFrame(() => {
      stateQueued = false;
      showSystem(S.system);
      if (['home', 'agent'].includes(S.page) && !S.panel) updateDeck();
      else if (S.page === 'map') { mapPage.render(); syncBar(); }
      else if (S.page === 'home' && S.panel) home.updatePanel();
    });
  });
  deckEvents.on('traffic', (m) => { // one message between agents: a comet on its line
    if (S.page !== 'map' || viewing.on()) return;
    try { mapPage.comet(m); } catch (x) { /* ignore */ }
  });
  deckEvents.on('machines', () => { machinesEvent().catch(() => {}); });
  deckEvents.on('map', (m) => { // the links or the positions changed
    if (S.page !== 'map' || viewing.on()) return;
    try { mapPage.setData(m); } catch (x) { /* ignore */ }
  });

  // Live job progress, the system and Telegram (/admin/v1/events).
  adminEvents.on('system', (sys) => { if (viewing.on()) return; try { showSystem(sys); shell.setConn(true); } catch (x) { /* ignore */ } });
  // A chat asked, was approved or denied, or an alert opened or closed.
  adminEvents.on('telegram', async () => { if (viewing.on()) return; await Promise.all([load('telegram'), load('state')]); showSystem(S.system); if (['telegram', 'home'].includes(S.page)) draw(true); });
  adminEvents.on('job', (j) => {
    if (viewing.on()) return;
    putJob(j);
    if (S.page === 'flash' && S.arg === j.id) draw();
    if ((S.page === 'boards' || S.page === 'board') && j.device && j.state === 'running') draw(false);
    if (j.kind === 'bluetooth-add' && (S.page === 'boards' || S.page === 'board') && Object.values(S.btAdd).includes(j.id)) draw(true);
    if (j.kind === 'app-update' && j.state === 'failed') toast(`The update didn't install: ${j.error}`, true);
    if ((S.page === 'updates' || S.page === 'home') && j.kind === 'app-update') draw(true);
    if (j.state !== 'running' && ['boards', 'board', 'updates', 'home'].includes(S.page)) refresh(true);
  });

  // ---- keys ---------------------------------------------------------------------------------------

  // keydown: keys on the deck: Esc goes back to the tiles, 1 to 9 answer the
  // agent that asks; Home's own (Esc leaves Panel view, ← and → turn the
  // deck's pages) are pages/HomePage.js's.
  function keydown(e) {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '');
    if (e.key === 'Escape') {
      if (S.page === 'home' && S.arg && agentBar.petOpen()) { agentBar.openPet(false); return; } // the pet: back to the chat
      if (S.page === 'home' && S.arg && (!typing || agentBar.contains(document.activeElement))) { document.activeElement?.blur(); closeBar(); return; }
      if (home.key(e, typing)) return;
      const back = router.page(S.page)?.back;
      if (back && !typing) browser.go(back);
      return;
    }
    // A digit is taken only while the agent asks: answer says so.
    if (!typing && S.page === 'agent') agentPage.key(e);
    if (!typing && barPage() && agentBar.id() && agentBar.details() && /^[1-9]$/.test(e.key) && agentBar.details().answer(e.key)) e.preventDefault();
    if (!typing && barPage() && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) { e.preventDefault(); barStep(e.key === 'ArrowRight' ? 1 : -1); return; }
    home.key(e, typing);
  }

  // mapEsc: Esc with the sidebar open over the map: the pet goes back to the
  // chat, then the sidebar closes. main.js runs it before the map's own keys
  // (capture), so the map keeps its selection.
  function mapEsc(e) {
    if (e.key !== 'Escape' || e.metaKey || e.ctrlKey || e.altKey || barPage() !== 'map' || mapPage.wall()) return;
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '');
    if (typing && !agentBar.contains(document.activeElement)) return;
    if (mapPage.menuOpen()) return; // the map's menu closes first
    e.stopPropagation();
    if (agentBar.petOpen()) { agentBar.openPet(false); return; }
    closeBar();
  }

  // ---- start ------------------------------------------------------------------------------------

  // start: the first read, the page the address names, then the event streams.
  // After a login link (signedIn, above) it goes on to the page the link
  // leads to instead, where the page starts again.
  async function start() {
    if (signedIn) { browser.arrive(await signedIn); return; }
    const [sys] = await Promise.all([load('system'), load('state'), load('machines')]);
    if (S.errors.system?.status === 404) frame.update({ notice: 'This service is too old for Settings: update agents deck.' });
    showSystem(sys);
    showMachines();
    await loadViews();
    viewing.start();
    if (browser.panelAsked()) S.panel = true;
    await nav.route(true);
    adminEvents.open();
    deckEvents.open();
  }

  return {
    route: (initial) => nav.route(initial),
    refresh: async (force) => { await nav.refresh(force); if (!document.hidden) { await loadViews(); viewing.tick(); } },
    fold: (on) => setFolded(on),
    resize, keydown, mapEsc,
    menus: { click: (e) => { menus.click(e); viewing.menus.click(e); }, key: (e) => { viewing.menus.key(e); menus.key(e); } },
    btPoll: () => boards.btPoll(),
    start,
  };
}
