// agents deck Settings. Every control calls the service's management API
// (/admin/v1, docs/protocol.md): the same calls the CLI makes. Plain DOM, no
// innerHTML: names and messages from the service are always text.

import { setSkew, rel } from './rules/clock.js';
import { devBoard } from './rules/boards.js';
import { say, pct } from './rules/formats.js';
import { poseOf, tileClass } from './rules/look.js';
import { AgentMap, dim, dimDrawing } from './map.js';
import { heartSVG } from './art/hearts.js';
import { petKind, levelAt, STAGES, STAGE_NAMES, STAGE_LEVEL, MOOD_NAMES, MAX_HEARTS } from './rules/levels.js';
import { h, sv, put, svgNode, swap } from './atoms/dom.js';
import { icon } from './atoms/icon.js';
import { petNode, setPet as drawPet, critter, projectFace } from './atoms/sprite.js';
import { setFace as drawFace } from './atoms/AgentFace.js';
import { Button } from './atoms/Button.js';
import { PageHead } from './atoms/PageHead.js';
import { BoardScreen } from './atoms/BoardScreen.js';
import { Note } from './atoms/Note.js';
import { tgDat, tgActs } from './atoms/tgParts.js';
import { radioKeys } from './molecules/ChoiceGroup.js';
import { SettingRow } from './molecules/SettingRow.js';
import { WifiForm } from './molecules/WifiForm.js';
import { ErrorBox } from './molecules/ErrorBox.js';
import { MenuButton } from './molecules/MenuButton.js';
import { Card } from './molecules/Card.js';
import { SetupSteps } from './molecules/SetupSteps.js';
import { agentName, asksYou, outUntil } from './rules/agent.js';
import { chipColor } from './atoms/swatch.js';
import { plural } from './rules/words.js';
import { visibleLimits, limitsOf as limitsOfIn } from './rules/limits.js';
import { boardsWaiting, updatesReady } from './rules/ready.js';
import { SPOTS, bySlot as bySlotOf, pageOf } from './rules/deckPages.js';
import { hasProjects as hasProjectsIn } from './rules/projectGroups.js';
import { TERM } from './art/colors.js';
import { hhmm, whenAt, whenShort } from './rules/time.js';
import {
  tgBridgesOf, tgAgentIn, tgNameIn, tgNameCapIn, tgEndedIn, tgOpenIn, tgBot, tgUser, tgChatName, tgKind, tgChatKey, tgTries, tgWho,
} from './rules/telegram.js';
import { MAX_FILE, firmwareOffers } from './rules/firmware.js';
import { AgentDetails } from './organisms/AgentDetails.js';
import { AgentTile } from './organisms/AgentTile.js';
import { MiniDeck } from './organisms/MiniDeck.js';
import { NeedsYouList } from './organisms/NeedsYouList.js';
import { HomePage } from './pages/HomePage.js';
import { KitPage } from './pages/KitPage.js';
import { GeneralPage } from './pages/GeneralPage.js';
import { UpdatesPage } from './pages/UpdatesPage.js';
import { TroubleshootPage } from './pages/TroubleshootPage.js';
import { AboutPage } from './pages/AboutPage.js';
import { AgentsPage } from './pages/AgentsPage.js';
import { StartPage } from './pages/StartPage.js';
import { TelegramPage } from './pages/TelegramPage.js';
import { NetworkPage } from './pages/NetworkPage.js';
import { BoardsPage } from './pages/BoardsPage.js';
import { BoardPage } from './pages/BoardPage.js';
import { NewBoardPage } from './pages/NewBoardPage.js';
import { FlashPage } from './pages/FlashPage.js';
import { Router, parseHash } from './pages/router.js';
import { Sidebar } from './templates/Sidebar.js';
import { PageFrame } from './templates/PageFrame.js';
import { Toasts } from './templates/Toasts.js';
import { SessionEnded } from './templates/SessionEnded.js';
import { onClient, api } from './data/client.js'; // api: the map's own writes (map.js) until it moves (UB11)
import * as queries from './data/queries.js';
import * as commands from './data/commands.js';
import { deckEvents, adminEvents } from './data/events.js';

// In the agents deck app the page sits in a native window: the shell
// injects window.agentsDeckApp at document start (and marks <html> with
// .in-app and .app-<platform>), so the page has no top bar of its own and
// "Back to the deck" shows the deck. Its user agent carries
// "AgentsDeckApp/<platform>" too, for older injections.
const APP = (() => {
  const a = window.agentsDeckApp;
  if (a && typeof a.platform === 'string') return a.platform;
  const m = /AgentsDeckApp\/(\w+)/.exec(navigator.userAgent);
  return m ? m[1] : '';
})();
if (APP) document.documentElement.classList.add('in-app', `app-${APP}`);
// The macOS app puts the status strip in its title bar row: it drags the
// window only over the sidebar, so tell it how wide the sidebar is.
if (window.agentsDeckApp && window.agentsDeckApp.titlebarRow) {
  document.documentElement.classList.add('app-row');
  const side = () => document.querySelector('.side');
  const tell = () => {
    const el = side();
    // The panel view covers the window: then only the traffic lights' corner drags.
    const left = document.querySelector('.panelview') ? 84 : el ? Math.round(el.getBoundingClientRect().width) : -1;
    if (left < 0 || left === told) return;
    told = left;
    try { window.agentsDeckApp.post({ action: 'titlebar', left }); } catch (e) { /* no app */ }
  };
  let told = -1;
  const watch = () => {
    const el = side();
    if (el && 'ResizeObserver' in window) new ResizeObserver(tell).observe(el);
    new MutationObserver(tell).observe(document.body, { childList: true, subtree: true });
    tell();
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', watch); else watch();
}

// appPost asks the app for something only it can do; false outside the app.
function appPost(action) {
  try {
    if (window.agentsDeckApp && typeof window.agentsDeckApp.post === 'function') {
      window.agentsDeckApp.post({ action });
      return true;
    }
  } catch (e) { /* no app */ }
  return false;
}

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

// ---- small helpers -----------------------------------------------------------------

const $ = (sel, el = document) => el.querySelector(sel);

// ---- the shell: the menu, the frame, toasts, "session ended" (templates/) ------------------------
// Their markup is in settings.html; the templates keep it current. The page
// reads and writes the browser for them (the address, the folded menu).

const sidebar = Sidebar({
  el: $('#side'),
  logo: critter({ hat: { shape: 'propeller', color: 'blue' }, spin: true, cut: '#141412' }),
  onFold: () => setFolded(!document.documentElement.classList.contains('folded')),
});
const frame = PageFrame({ el: $('#main') });
const toasts = Toasts({ el: $('#toast') });
const sessionEnded = SessionEnded({ el: $('#expired') });

let connOK = true;
function setConn(ok, why) {
  const changed = connOK !== ok;
  connOK = ok;
  frame.update({ notice: ok ? null : why || "The service isn't answering. It may be restarting: this page tries again by itself." });
  sidebar.update({ foot: { text: ok ? (S.system ? `${S.system.version} · service running` : 'service running') : 'service not answering', bad: !ok } });
  if (changed) drawTop();
}

// The one HTTP client (data/client.js) says here when the service stops or
// starts answering, and when the session ends.
onClient({ connection: (ok) => setConn(ok), expired: () => showExpired() });

function showExpired() {
  sessionEnded.update({ open: true, inApp: !!APP });
}

function toast(msg, bad) {
  toasts.update({ message: msg, bad });
}

// busy runs an action with its button marked busy; errors become a toast.
async function busy(btn, fn, okMsg) {
  if (btn) { btn.disabled = true; btn.setAttribute('aria-busy', 'true'); }
  try {
    const r = await fn();
    if (okMsg) toast(typeof okMsg === 'function' ? okMsg(r) : okMsg);
    return r;
  } catch (e) {
    if (e.status !== 401) toast(e.message, true);
    return undefined;
  } finally {
    if (btn && btn.isConnected) { btn.disabled = false; btn.removeAttribute('aria-busy'); }
  }
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (e) {
    const ta = h('textarea', { 'aria-hidden': 'true' });
    ta.value = text;
    ta.className = 'sr';
    document.body.append(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (x) { ok = false; }
    ta.remove();
    return ok;
  }
}
const copied = async (text, what = 'Copied') => toast(await copyText(text) ? what : 'Couldn\'t copy: select it by hand', false);

// ---- building blocks -----------------------------------------------------------------------

// The page's building blocks are components now (atoms/, molecules/); these
// keep the page's short calls to them.
const btn = (text, onclick, cls = '', attrs = {}) => Button({ text, onClick: onclick, cls, attrs }).el;
// head: the page's eyebrow and headline (the headline may end in an
// orange italic word).
const head = (eyebrow, title, em) => PageHead({ eyebrow, title, em }).el;
// row: a line in a block (molecules/SettingRow.js).
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;

const note = (text, cls = '') => Note({ text, cls }).el;

// errorBox: a page that couldn't load (molecules/ErrorBox.js).
const errorBox = (msg, retry) => ErrorBox({ message: msg, onRetry: retry }).el;

// render swaps a page body, keeping focus on the same control when it is
// still there, and leaves it alone while you type in it (atoms/dom.js swap).
const render = (id, build, force) => swap(document.getElementById(id), build, force);

// putJob keeps the newest news of a job: the event stream can tell that a
// job ended before the answer that started it arrives.
function putJob(j) {
  const old = S.jobs[j.id];
  if (old && old.state !== 'running' && j.state === 'running') return;
  S.jobs[j.id] = j;
}

// ---- boards: their real screens -------------------------------------------------------------

// screen: the board's own screen in its frame (atoms/BoardScreen.js); size
// xs, (64), mid, lg or xl.
const screen = (key, size = '', off = false, kind = '') => BoardScreen({ board: key, size, off, kind }).el;
const devScreen = (d, size) => screen(devBoard(d), size, !d.online, d.kind);

// ---- data ------------------------------------------------------------------------------

async function load(what) {
  try {
    const r = await queries.read(what);
    S[what] = what === 'accounts' ? (r?.accounts || []) : r;
    if (what === 'system' || what === 'settings') showConfigProblem(r?.configProblem);
    if (what === 'state' && r?.server?.time) setSkew(Date.parse(r.server.time) - Date.now());
    delete S.errors[what];
  } catch (e) {
    S.errors[what] = e;
  }
  return S[what];
}

const loadAll = (...names) => Promise.all(names.map(load));

// showConfigProblem: config.json was broken when the service started, so it
// runs closed. The line says what to fix; it stays until the service runs on
// a good file.
function showConfigProblem(text) {
  frame.update({ config: text });
}

function firstError(page) {
  for (const n of router.needs(page)) if (S.errors[n]) return S.errors[n];
  return null;
}

// ---- the chrome: counts in the sidebar and the bar on top ------------------------------------

const agentsList = () => S.state?.agents || [];

function showSystem(sys) {
  if (!sys) return;
  S.system = sys;
  setConn(connOK);
  const tg = tgNeedCount(), agents = agentsList().filter(asksYou).length, need = agents + tg;
  const w = boardsWaiting(sys);
  const u = updatesReady(sys);
  sidebar.update({
    counts: {
      home: { n: need, label: tg ? `${plural(need, 'thing')} need${need === 1 ? 's' : ''} you` : `${plural(need, 'agent')} need${need === 1 ? 's' : ''} you` },
      boards: { n: w, label: `${plural(w, 'board')} waiting` },
      updates: { n: u, label: plural(u, 'update') },
    },
  });
  drawTop();
}

// drawTop: the bar over every page but Home and what opens from it: the
// CPU, who needs you, updates, boards waiting, and the service.
function drawTop() {
  const show = !!S.page && router.page(S.page)?.top !== false;
  if (!show) { frame.update({ top: null }); return; }
  const sys = S.system || {};
  const c = cpuOf();
  frame.update({
    top: {
      cpu: c ? { text: pct(c.percent), busy: c.busy, title: c.busy ? `The ${machine()} is busy` : null } : null,
      need: agentsList().filter(asksYou).length + tgNeedCount(),
      updates: updatesReady(sys),
      boards: boardsWaiting(sys),
      ok: connOK,
      version: sys.version || '',
    },
  });
}

// ---- the CPU guard: when the computer is busy ------------------------------------------------
// S.system.cpu (absent while the guard is off): how busy the whole computer
// is, and whether queued prompts are held.

const machine = () => ((S.system?.platform || '').startsWith('darwin') ? 'Mac' : 'computer');
const cpuOf = () => (S.system?.cpu?.available ? S.system.cpu : null);
const minutesSince = (iso) => plural(Math.max(1, Math.round((Date.now() - Date.parse(iso)) / 60000)), 'minute');

// cpuRelease is Send them now: queued prompts go in although the computer
// is busy, until it is calm again.
const cpuRelease = (el) => busy(el, async () => {
  S.system.cpu = await commands.cpuRelease();
  showSystem(S.system);
  updateDeck();
}, 'Sending the queued prompts');

// The limit in use (S.system.cpu): where it comes from and until when.
// limitSays: the banner's words for the limit.
function limitSays(c) {
  const until = c.until ? ` until ${whenAt(c.until)}` : '';
  if (c.limitFrom === 'schedule') return `Your limit is ${c.limit}%${until}, from the schedule.`;
  if (c.limitFrom === 'override') return `Your limit is ${c.limit}%${until}, set by ${c.by || 'hand'}.`;
  return `Your limit is ${c.limit}%${c.scheduled ? until : ''}.`;
}
// cpuSecond: the strip's CPU cell, its second line.
function cpuSecond(c) {
  if (c.busy) return machine() === 'Mac' ? 'Mac busy' : 'busy';
  if (c.limitFrom === 'override') return c.until ? `${c.limit}% till ${whenShort(c.until)}` : `limit ${c.limit}%`;
  return c.scheduled ? `limit ${c.limit}%` : 'calm';
}

// cpuBlock: on Home while the computer is busy: a warning (how busy, for
// how long, where the limit comes from, what waits, Send them now) and a
// link to who uses the CPU, in Settings.
function cpuBlock() {
  const c = cpuOf();
  if (!c || !c.busy) return null;
  const under = `under ${c.limit - 10}% for a minute`;
  let what = `Nothing is held: Hold queued prompts is off in Settings, Agents.`;
  if (c.released) what = `Queued prompts go in anyway until it is ${under}.`;
  else if (c.hold && c.held) what = `${plural(c.held, 'queued prompt')} wait${c.held === 1 ? 's' : ''} until it is ${under}.`;
  else if (c.hold) what = `Queued prompts wait until it is ${under}.`;
  const byYou = (id) => (c.slowedByYou ? c.slowedByYou.includes(id) : !!agentsList().find((x) => x.id === id)?.slowedByYou);
  const picked = (c.slowed || []).filter((id) => !byYou(id)).length; // the guard's picks, not yours
  if (picked) {
    what += ` ${picked === 1 ? 'The heaviest agent runs' : `The ${say(picked).toLowerCase()} heaviest agents run`} in the background until ${what.endsWith('for a minute.') ? 'then' : `the ${machine()} is calm`}.`;
  }
  return h('div', { class: 'ask cpuask', role: 'status' },
    h('span', { class: 'af', 'aria-hidden': 'true' }, icon('gauge', 30, 2.2)),
    h('span', { class: 'grow' },
      h('b', {}, h('span', { class: 'sr' }, `${machine() === 'Mac' ? 'The Mac' : 'This computer'} is busy. `), `${pct(c.percent)} of the CPU for ${minutesSince(c.since)}. ${limitSays(c)}`),
      h('span', {}, what, ' ', h('a', { href: '#agents/cpu-top', 'data-k': 'cpu-who' }, 'Who uses it'))),
    c.hold && c.held ? btn('Send them now', (e) => cpuRelease(e.currentTarget), 'dark fix', { 'data-k': 'cpu-release' }) : null);
}

// The sidebar folds to an icon rail; the choice is remembered here only.
function setFolded(on) {
  document.documentElement.classList.toggle('folded', on);
  sidebar.update({ folded: on });
  try { localStorage.setItem('settings.sidebar', on ? 'folded' : 'open'); } catch (e) { /* private window */ }
}

// ---- Home: the deck (pages/HomePage.js) ------------------------------------------------------
// Home and Panel view are pages/HomePage.js. The page here hands it what it
// has read and the browser it may not touch itself: the window's size, the
// address, and what this browser remembers for Home.

// setPet: the pet atom, with the burst of an egg you are watching hatch.
// setFace: an agent's small face (atoms/AgentFace.js), with the same burst.
const hatchFx = (a) => ({ hatching: Date.now() < (hatching.get(a.id) || 0), born: Date.now() < (bornUntil.get(a.id) || 0) });
const setPet = (el, a, more = {}) => drawPet(el, a, { ...hatchFx(a), ...more });
const setFace = (el, a, pose) => drawFace(el, a, pose, hatchFx(a));

// Hatching you witness: an egg that has eaten enough waits, ready, until you
// open its agent or its pet. Then it bursts (1.4 s) and the service hatches
// it; every screen sees the new pet. hatching: id → when the burst ends (0
// once asked, until the state shows it hatched); bornUntil: the pop-in.
const hatching = new Map();
const bornUntil = new Map();
const HATCH_MS = 1400;
function seeHatch(a) {
  if (!a?.pet?.ready || hatching.has(a.id) || document.visibilityState !== 'visible') return;
  hatching.set(a.id, Date.now() + HATCH_MS);
  setTimeout(async () => {
    hatching.set(a.id, 0);
    try {
      await commands.petHatch(a.id);
      bornUntil.set(a.id, Date.now() + 1500);
    } catch (ex) { if (ex.status !== 409 && ex.status !== 401) toast(ex.message, true); }
    await load('state');
    updateDeck();
  }, HATCH_MS);
}

const HOME_PREF = 'settings.home';
const bySlot = () => bySlotOf(agentsList());
const hasProjects = () => hasProjectsIn(S.projects?.projects, agentsList());
const limitsList = () => visibleLimits(S.state?.limits);
const limitsOf = (a) => limitsOfIn(limitsList(), a);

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
  connected: () => connOK,
  prefs: {
    read: () => { try { return JSON.parse(localStorage.getItem(HOME_PREF) || 'null'); } catch (e) { return null; /* private window */ } },
    write: (v) => { try { localStorage.setItem(HOME_PREF, JSON.stringify(v)); } catch (e) { /* private window */ } },
  },
  viewport: () => ({ width: window.innerWidth, height: window.innerHeight }),
  dropPanelAddress: () => history.replaceState(null, '', location.pathname + location.hash),
  cpu: { now: () => cpuOf(), second: (c) => cpuSecond(c), block: () => cpuBlock() },
  boardScreen: (d, size) => devScreen(d, size),
  telegram: { needs: () => tgNeeds(), needCard: (n) => tgNeedCard(n), heldCards: () => tgHeldCards() },
  projectFace: (p) => projectFace(p),
});

// updateDeck: the sidebar, an agent's page and Home follow the state.
function updateDeck() {
  syncBar();
  if (S.page === 'agent') return updateAgent();
  home.update();
  return undefined;
}
// ---- an agent: its details, on its page and in the sidebar -----------------------------------
//
// One organism, AgentDetails (organisms/AgentDetails.js): narrow in the
// sidebar beside Home and over the map, wide on the agent's page. The page
// reads (the agent, its queue, its usage) and passes them down, with the
// commands as functions.

let agentView = null; // { id, details, side, crumbs, back, tg }
// The answers on their way, kept here so a redraw and the other view of the
// agent (the sidebar, its page) show them: prompt id -> { key, status }.
const sending = new Map();

// queueOf: an agent's queued prompts. They are read again when the count,
// its status or the CPU guard changes; the details redraw when they come.
const queues = new Map(); // id -> { sig, items, error }
function queueOf(a) {
  const sig = `${a.queued || 0}|${a.status}|${a.statusSince || ''}|${S.system?.cpu?.hold ? 'held' : ''}`;
  let q = queues.get(a.id);
  if (q && q.sig === sig) return q;
  q = { sig, items: a.queued ? q?.items || [] : [], error: '' };
  queues.set(a.id, q);
  if (a.queued) {
    queries.agentQueue(a.id).then((r) => { if (queues.get(a.id) === q) { q.items = r?.queue || []; redrawAgent(); } },
      (ex) => { if (ex.status !== 401 && queues.get(a.id) === q) { q.error = `Queued prompts: ${ex.message}`; redrawAgent(); } });
  }
  return q;
}
const redrawAgent = () => { syncBar(); if (S.page === 'agent') updateAgent(); };

// agentCmd: what the details may do with an agent.
function agentCmd(a) {
  const reload = async () => { await load('state'); updateDeck(); };
  return {
    focus: () => commands.agentFocus(a.id),
    resume: () => commands.agentResume(a.id),
    interrupt: () => commands.agentInterrupt(a.id),
    answer: (promptId, key) => commands.agentAnswer(a.id, promptId, key),
    prompt: async (body) => { const r = await commands.agentPrompt(a.id, body); if (r?.status === 'queued') await reload(); return r; },
    cancelQueued: async (it) => {
      let gone = false;
      try {
        await commands.queueCancel(a.id, it.id);
      } catch (ex) {
        if (ex.status !== 404) throw ex;
        gone = true;
      }
      queues.delete(a.id);
      await reload();
      return gone;
    },
    releaseQueue: (el) => cpuRelease(el),
    handoff: (account) => commands.agentHandoff(a.id, account),
    dismiss: () => commands.agentDismiss(a.id),
    hat: async (body) => { await commands.agentHat(a.id, body); await reload(); },
    // From the page, its pet opens in the sidebar over Home.
    openPet: () => { if (S.page === 'agent') { pendingPet = a.id; location.hash = `#home/${encodeURIComponent(a.id)}`; } else openPet(true); },
    close: closeBar,
  };
}

// detailsProps: what AgentDetails draws an agent from.
const detailsProps = (a, wide) => ({
  agent: a, wide, accounts: S.accounts || [], queue: queueOf(a), held: !!S.system?.cpu?.hold, machine: machine(),
  limits: limitsOf(a), outUntil: outUntil(a), panel: !!S.panel, ...hatchFx(a),
  sent: a.waiting ? sending.get(a.waiting.id) : null, onSending: (id, s) => { if (s) sending.set(id, s); else sending.delete(id); }, cmd: agentCmd(a),
  telegram: wide ? agentView?.tg : null, fullHref: `#agent/${encodeURIComponent(a.id)}`,
});

// miniDeck: the deck in small, beside an agent: its page, the agent
// outlined (organisms/MiniDeck.js).
const miniDeck = (page, cur, landing) => MiniDeck({ agents: agentsList(), page, current: cur, landing, fx: hatchFx }).el;

// The agent's page: AgentDetails wide, and beside it the deck in small and
// who else needs you. Over it: back to the deck, and the agents before and
// after (among the waiting ones while this one waits).
function drawAgent() {
  const a = agentsList().find((x) => x.id === S.arg);
  agentView = null;
  const back = h('a', { class: 'btn link', href: '#home', 'data-k': 'deck-back' }, icon('back', 14), 'Deck');
  if (!a) return [h('div', { class: 'crumbs' }, back), head('Deck', 'This agent isn\'t on the deck', 'any more.'), note('It ended or was removed.')];
  const side = h('div', { class: 'agentside' });
  const crumbs = h('div', { class: 'crumbs' });
  const tg = h('div', { class: 'blk tgherewrap', hidden: true });
  agentView = { id: a.id, details: null, side, crumbs, back, tg };
  fillAgent();
  return [crumbs, h('div', { class: 'deckrow agentrow' }, agentView.details.el, side)];
}

function updateAgent() {
  if (!agentView || !agentView.details.el.isConnected) return;
  if (!agentsList().some((x) => x.id === agentView.id)) { draw(true); return; }
  fillAgent();
}

function fillAgent() {
  const a = agentsList().find((x) => x.id === agentView.id);
  const list = a.status === 'waiting' ? agentsList().filter((x) => x.status === 'waiting') : bySlot();
  const i = list.findIndex((x) => x.id === a.id);
  const step = (d) => list[(i + d + list.length) % list.length];
  const nav = (d, label, path) => h('a', { class: 'ico', href: `#agent/${encodeURIComponent(step(d).id)}`, 'aria-label': label }, sv('svg', { width: 16, height: 16, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': 2, 'stroke-linecap': 'round', 'aria-hidden': 'true' }, sv('path', { d: path })));
  put(agentView.crumbs, agentView.back, h('span', { class: 'kl' }, `/ ${agentName(a)}`), h('span', { class: 'sp' }),
    list.length > 1 ? nav(-1, 'Previous agent', 'M14.5 5.5L8 12l6.5 6.5') : null,
    h('span', { class: 'sub' }, `${i + 1} of ${list.length}${a.status === 'waiting' ? ' waiting' : ''}`),
    list.length > 1 ? nav(1, 'Next agent', 'M9.5 5.5L16 12l-6.5 6.5') : null);
  const page = pageOf(a);
  const others = agentsList().filter((x) => asksYou(x) && x.id !== a.id);
  put(agentView.side, h('span', { class: 'kl' }, 'The deck'), miniDeck(page, a.id),
    others.length ? NeedsYouList({ title: a.status === 'waiting' ? 'Next waiting' : 'Needs you', agents: others, max: 4, href: (x) => `#${S.page === 'home' ? 'home' : 'agent'}/${encodeURIComponent(x.id)}`, fx: hatchFx }).el : null);
  const props = detailsProps(a, true);
  if (agentView.details) agentView.details.update(props); else agentView.details = AgentDetails(props);
  tgHere(agentView.tg, a);
}

// ---- the sidebar: an agent beside the deck ----------------------------------------------------
//
// A tile on Home opens its agent in an orange column on the right (#home/<id>);
// the deck (or Panel view) gives it room. AgentDetails, narrow: the same
// answers, prompt box and queue as the agent's page; Full page ↗ has the rest.

let bar = null; // { el, body, pane, id, details, pet, petSig }
let pendingPet = ''; // the agent's page asked for its pet: open it with the sidebar

function barEl() {
  if (bar) return bar;
  const body = h('div', { class: 'abbody' });
  const pane = h('section', { class: 'abpane', 'aria-label': 'Its pet' });
  const el = h('aside', { class: 'agentbar', id: 'agentbar', 'aria-label': 'Agent', 'aria-hidden': 'true', inert: '' }, h('div', { class: 'abin' }, body, pane));
  document.body.append(el);
  bar = { el, body, pane, id: '', details: null, pet: '', petSig: '' };
  return bar;
}

// barPage: the page the sidebar is open over (Home or the map), or '' when it is closed.
const barPage = () => ((S.page === 'home' || S.page === 'map') && S.arg ? S.page : '');
function closeBar() { const p = barPage(); if (p) location.hash = `#${p}`; }

// openPet shows the agent's pet in the sidebar, widened over the deck, or
// goes back to the chat. Nothing opens it but you.
function openPet(on) {
  const b = barEl();
  b.pet = on ? b.id : '';
  b.petSig = '';
  syncBar();
  if (on) b.pane.querySelector('[data-k="pet-back"]')?.focus({ preventScroll: true });
  else b.details?.focusPet();
}
const petOpen = () => !!bar?.pet && bar.pet === bar.id && bar.el.classList.contains('petv');

// fillPet draws the pet's view across the widened sidebar: the pet big on a
// square stage, beside it its name, what it is and its level bar with the
// numbers; then its numbers in a row, the stages it grows through and what
// comes next.
function fillPet(pane, a) {
  const p = a.pet;
  const hatch = Date.now() < (hatching.get(a.id) || 0), born = Date.now() < (bornUntil.get(a.id) || 0);
  const sig = JSON.stringify([p, a.hat, poseOf(a), a.id, hatch, born, !!S.panel]);
  if (bar.petSig === sig) return;
  bar.petSig = sig;
  const mystery = !p.hat && (p.level || 0) < 5;
  const big = h('span', { class: 'spr pet' });
  setPet(big, a, { mystery });
  const lv = p.level || 0;
  const egg = p.stage === 'egg';
  const from = egg ? 0 : (p.levelFrom ?? levelAt(lv, p)), to = p.nextAt || levelAt(lv + 1, p);
  const pct = Math.max(0, Math.min(100, Math.round(((p.ate - from) / Math.max(1, to - from)) * 100)));
  const left = Math.max(0, to - p.ate);
  const N = (n) => Math.round(n).toLocaleString();
  const hatched = p.hatchedAt ? new Date(p.hatchedAt).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '';
  const stat = (name, cls, value, sub, extra) => h('div', { class: `pvstat ${cls}` }, h('span', { class: 'pvk' }, name), h('b', { class: 'pvv' }, value), extra || null, h('span', { class: 'pvs' }, sub));
  const hearts = h('span', { class: 'pvhearts' });
  for (let i = 0; i < MAX_HEARTS; i++) hearts.append(svgNode(heartSVG(i < (p.hearts || 0))));
  // The level bar: where this level started, the tokens now, the next level.
  const level = h('div', { class: 'pvlevel' },
    h('div', { class: 'pvlh' },
      h('span', { class: 'pvk' }, egg ? (p.ready ? 'Ready to hatch' : 'Until it hatches') : `Level ${lv} → ${lv + 1}`),
      h('b', { class: 'pvpct' }, `${pct}%`)),
    h('span', { class: 'petbar', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(pct),
      'aria-label': egg ? 'Food until it hatches' : `Food to level ${lv + 1}` }, barFill(pct)),
    h('div', { class: 'pvnums' },
      h('span', {}, h('b', {}, N(p.ate)), ' tokens now'),
      h('span', { class: 'r' }, h('b', {}, N(to)), egg ? ' to hatch' : ` for level ${lv + 1}`)),
    h('span', { class: 'pvleft' }, egg && p.ready ? (hatch ? 'Hatching…' : 'It hatches now that you are here.') : `${N(left)} tokens to go${egg ? '' : `, from ${N(from)} where level ${lv} began`}`));
  const at = STAGES.indexOf(p.stage);
  // Each stage as this pet looks there: its own hat from a kid on, its aura
  // from strong on; the "?" of a hat not found yet only on the stage it is
  // at. Stages not reached are dark shapes.
  const small = (stage, sil, here) => {
    const s2 = h('span', { class: 'spr pet' });
    s2.append(petNode({ stage, mood: 'fed', ate: stage === 'egg' ? p.ate : 0, ready: stage === 'egg' && p.ready, hat: sil ? null : p.hat },
      { hat: a.hat, still: true, glow: !sil, sil, mystery: here && !p.hat && lv < 5 }).node);
    return s2;
  };
  const growth = h('ol', { class: 'pvgrow' }, STAGES.map((st, i) =>
    h('li', { class: i === at ? 'on' : i > at ? 'off' : '', 'aria-current': i === at ? 'step' : null },
      h('span', { class: 'pvst' }, small(st, i > at ? '#3B3A36' : '', i === at)),
      h('span', { class: 'pvsn' }, STAGE_NAMES[st]), h('span', { class: 'pvsl' }, i > at ? `level ${STAGE_LEVEL[st]}` : i === at ? 'now' : 'done'))));
  const next = STAGES[at + 1];
  const nextAt = next ? levelAt(STAGE_LEVEL[next], p) : 0;
  const nextEl = next
    ? h('div', { class: 'pvnext' }, h('span', { class: 'pvst' }, small(next, '#55524B')), h('div', {},
      h('span', { class: 'pvk' }, `Next · level ${STAGE_LEVEL[next]}`), h('b', {}, next === 'baby' ? 'It hatches' : `${STAGE_NAMES[next]}${next === 'kid' ? ': its hat shows' : STAGE_LEVEL[next] >= 20 ? ': a new glow' : ''}`),
      h('span', { class: 'pvs' }, `at ${N(nextAt)} tokens eaten, ${N(Math.max(0, nextAt - p.ate))} to go`)))
    : h('div', { class: 'pvnext' }, h('div', {}, h('span', { class: 'pvk' }, 'Next'), h('b', {}, 'Every stage reached'), h('span', { class: 'pvs' }, 'Levels go on: there is no top.')));
  const hatName = p.hat ? `${p.hat.color} ${p.hat.shape}` : '?';
  put(pane,
    h('div', { class: 'pvhd' },
      h('button', { type: 'button', class: 'pvback', 'data-k': 'pet-back', onclick: () => openPet(false) }, icon('back', 14, 2.2), 'Back to the chat'),
      h('span', { class: 'pvt' }, `${agentName(a)} · its pet`),
      h('button', { type: 'button', class: 'abx', 'aria-label': 'Close (Esc closes the pet)', title: 'Close', onclick: closeBar }, icon('x', 16, 2.2))),
    h('div', { class: 'pvbd' },
      S.panel ? h('div', { class: 'pvacts' }, h('button', { type: 'button', class: 'btn sm sq', 'data-k': 'pet-back-sq', 'aria-label': 'Back to the agent', title: 'Back to the agent', onclick: () => openPet(false) }, icon('back', 14, 2.2))) : null,
      h('div', { class: 'pvtop' },
        h('div', { class: 'pvbox' }, big),
        h('div', { class: 'petid' },
          h('div', { class: 'pvinfo' },
            h('h2', { class: 'serif pvname' }, agentName(a)), // its agent's name: pets' own names aren't shown for now
            h('span', { class: 'pvkind' }, `${petKind(p)} · level ${lv}`),
            h('span', { class: 'pvline dim' }, hatched ? `Hatched ${hatched}` : p.ready ? 'Ready to hatch' : `Hatches at ${N(to)} tokens`)),
          level)),
      h('div', { class: 'pvstats' },
        stat('Strength', 'hp', `${p.hearts || 0} of ${MAX_HEARTS}`, MOOD_NAMES[p.mood] || p.mood || '', hearts),
        stat('Ate', 'ate', N(p.ate), 'tokens, input and output, all time'),
        stat('Hat', 'hat', hatName, p.hat ? 'found when it hatched' : 'a surprise: it shows at level 5'),
        stat('Hatched', 'age', hatched || 'not yet', hatched ? `on ${agentName(a)}` : p.ready ? 'open its agent to see it' : `at ${N(to)} tokens`)),
      h('div', { class: 'pvsec' }, h('span', { class: 'pvk' }, 'Growth'), growth),
      nextEl));
}
const barFill = (pct) => { const i = h('i', {}); i.style.width = `${pct}%`; return i; };

// syncBar opens, fills or closes the sidebar for the page and the state.
function syncBar() {
  const b = barEl();
  const want = barPage() ? S.arg : '';
  const a = want ? agentsList().find((x) => x.id === want) : null;
  if (want && !a && S.state) { history.replaceState(null, '', `#${S.page}`); S.arg = ''; } // it ended
  const open = !!a;
  document.documentElement.classList.toggle('barred', open);
  b.el.setAttribute('aria-hidden', open ? 'false' : 'true');
  b.el.inert = !open;
  fitDeck(open);
  if (!a) { b.id = ''; b.pet = ''; b.el.classList.remove('petv'); return; } // the last agent stays while it slides out
  if (pendingPet) { if (pendingPet === a.id) b.pet = a.id; pendingPet = ''; }
  if (b.pet && b.pet !== a.id) b.pet = ''; // another agent: its chat
  if (!a.pet?.ready && hatching.get(a.id) === 0) hatching.delete(a.id); // it hatched
  seeHatch(a); // you see its sidebar: a ready egg hatches
  const props = detailsProps(a, false);
  if (b.id !== a.id) {
    // another agent, or opened again: drawn afresh, from the top
    const hadFocus = b.body.contains(document.activeElement) && document.activeElement.tagName !== 'INPUT';
    b.id = a.id;
    b.details = AgentDetails(props);
    b.body.replaceWith(b.details.el);
    b.body = b.details.el;
    b.el.querySelector('.abin').scrollTop = 0;
    if (hadFocus) b.details.focus();
  } else b.details.update(props);
  const pet = !!b.pet && !!a.pet; // pets turned off: back to the chat
  b.el.classList.toggle('petv', pet);
  b.body.hidden = pet;
  b.pane.hidden = !pet;
  if (pet) fillPet(b.pane, a);
  fitPanel();
  fitDeck(open); // again, now that it is the chat or the pet: back to the chat scales the deck back at once
}

// fitDeck: Home's deck keeps clear of the sidebar (pages/HomePage.js);
// fitPanel: Panel view's screen fits the window.
const fitDeck = (open) => home.fitDeck(open, () => barEl().el.classList.contains('petv'));
const fitPanel = () => home.fitPanel();
window.addEventListener('resize', () => { fitDeck(document.documentElement.classList.contains('barred')); fitPanel(); });

// barStep: ← and → while the sidebar is open go to the agent before or after.
function barStep(d) {
  const list = home.order();
  const i = list.findIndex((x) => x.id === S.arg);
  if (i < 0 || list.length < 2) return;
  location.hash = `#${barPage()}/${encodeURIComponent(list[(i + d + list.length) % list.length].id)}`;
}

// ---- start an agent, in a project -------------------------------------------------------------

// The page itself is pages/StartPage.js; this is what it reads and does.
const startPage = StartPage({ el: document.getElementById('start-body') });
const startProps = () => ({
  arg: S.arg, projects: S.projects, accounts: S.agents?.accounts || [], live: S.live, spots: SPOTS,
  deckNow: agentsList, miniDeck, busy, toast, reload: loadAll, redraw: draw,
  go: (hash) => { location.hash = hash; },
});

// ---- Ready for you: the card, and installing the app update ------------------------------------

// rcard: the card for something ready for you (molecules/Card.js).
const rcard = (vis, eyebrow, title, meta, acts, cls = '') => Card({ vis, eyebrow, title, meta, actions: acts, cls }).el;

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
  settings: S.settings, platform: S.system?.platform, agents: agentsList(), inApp: !!APP, confirmOff: S.confirmLoginOff,
  drawFace: setFace,
  onConfirmOff: (on, redraw = true) => { S.confirmLoginOff = on; if (redraw) draw(); },
  onPatch: patchSettings,
  onCli: (install, el) => busy(el, async () => {
    S.settings.cli = await commands.cliInstall(install);
    draw();
  }, install ? 'Installed the agentctl command' : 'Removed the agentctl command'),
  onOpenBrowser: () => { if (!appPost('dashboard')) location.href = '/'; },
});

// ---- Agents ------------------------------------------------------------------------------

// Folders you said aren't projects: this browser remembers them.
let notProjects = [];
try { notProjects = JSON.parse(localStorage.getItem('settings.notProjects') || '[]'); } catch (e) { notProjects = []; }

// The page itself is pages/AgentsPage.js, with organisms/McpAccess.js and
// CpuGuard.js; this is what it reads and does.
const agentsPage = AgentsPage({ el: document.getElementById('agents-body') });
const agentsProps = () => ({
  agents: S.agents, settings: S.settings, live: S.live, liveError: S.errors.live,
  projects: S.projects, projectsError: S.errors.projects, mcp: S.mcp, mcpError: S.errors.mcp,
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
    try { localStorage.setItem('settings.notProjects', JSON.stringify(notProjects)); } catch (e) { /* private window */ }
    draw(true);
  },
  drawFace: setFace, busy, toast, reload: loadAll, redraw: draw, copy: copied, patch: patchSettings,
  setSettings: (s) => { S.settings = s; },
  setCpu: (c) => { S.system.cpu = c; showSystem(S.system); },
});

// ---- devices: actions --------------------------------------------------------------------
// The Boards pages (pages/BoardsPage.js, BoardPage.js, NewBoardPage.js,
// FlashPage.js) draw; these are what their buttons do, since they toast,
// redraw and move to another address.

async function deviceAction(d, action, body, btnEl, okMsg) {
  const r = await busy(btnEl, () => commands.deviceAction(d.id, action, body), okMsg);
  await loadAll('devices', 'system');
  showSystem(S.system);
  if (action === 'remove' && r !== undefined && S.page === 'board' && S.arg === d.id) { location.hash = d.kind === 'network' ? '#network' : '#boards'; return r; }
  draw(true);
  return r;
}

// updateDevice installs what the board's line offers: the latest release,
// or the build made on this computer (source local).
async function updateDevice(d, btnEl) {
  const st = d.status || d.update || {};
  const body = st.source === 'local' ? { source: 'local', version: st.latest || st.version } : {};
  const job = await busy(btnEl, () => commands.deviceAction(d.id, 'update', body));
  if (job && job.id) {
    putJob(job);
    location.hash = `#flash/${job.id}`;
  }
}

// wifiForm: another Wi-Fi for a board (molecules/WifiForm.js), on Network
// and on a board's page.
const wifiForm = (d, onDone) => WifiForm({
  device: d, ssid: S.settings?.wifi?.ssid || S.devices?.wifiDefault || '',
  onCancel: () => { S.open.wifi = ''; draw(); },
  onSend: async (ssid, password) => {
    const r = await commands.deviceWifi(d.id, ssid, password);
    S.open.wifi = '';
    toast(r?.message || 'Sent');
    if (onDone) await onDone();
    draw(true);
  },
}).el;

// A firmware file picked on this computer (molecules/FileButton.js), read
// by the service, then installed once you confirm (molecules/FirmwareFile.js).
// t is its target (rules/firmware.js); its state is S.file[t.key].
async function uploadFile(t, f) {
  const st = { stage: 'reading', name: f.name, size: f.size };
  S.file[t.key] = st;
  draw(true);
  if (f.size > MAX_FILE) { st.stage = 'error'; st.error = 'The file is bigger than 32 MB, more than any board\'s flash.'; draw(true); return; }
  try {
    const data = await commands.firmwareFileSend(t.base, f);
    if (data === undefined) { delete S.file[t.key]; return; } // the session ended
    Object.assign(st, { stage: 'confirm', up: data, version: data.version || '' });
  } catch (e) {
    st.stage = 'error';
    st.error = e instanceof TypeError ? 'The service isn\'t answering. It may be restarting.' : e.message;
  }
  if (S.file[t.key] === st) draw(true);
}

async function installFile(t, st, btnEl) {
  const input = $(`#fv-${CSS.escape(t.key)}`);
  const version = input ? input.value.trim() : st.version;
  if (st.up.via === 'wifi' && !version) { st.error = 'Give the version the firmware reports.'; draw(true); input?.focus(); return; }
  st.error = '';
  const job = await busy(btnEl, async () => {
    try {
      return await commands.firmwareFileInstall(t.base, t.port ? { file: st.up.file } : { file: st.up.file, version });
    } catch (e) {
      if (e.status === 409 && e.data.job) return queries.job(e.data.job);
      st.error = e.message;
      draw(true);
      return undefined;
    }
  });
  if (job && job.id) {
    delete S.file[t.key];
    putJob(job);
    t.onJob?.(job);
    location.hash = `#flash/${job.id}`;
  }
}

const closeFile = (key) => { delete S.file[key]; draw(true); };

async function portAction(p, action, body, btnEl, okMsg) {
  const r = await busy(btnEl, () => commands.portAction(p.id, action, body), okMsg);
  await loadAll('ports', 'system');
  showSystem(S.system);
  draw(true);
  return r;
}

const cancelJob = (id, el) => busy(el, () => commands.jobCancel(id));

// ---- Bluetooth: looking for boards, and adding one --------------------------------------------

async function btScan(on, el) {
  await busy(el, () => commands.bluetoothScan(on)); // a refusal says why in a toast
  await loadAll('bt', 'btBoards');
  draw(true);
}

// btAddFor: add a board you already have over Bluetooth, from its own page:
// look for it (a few seconds at most), then add it as Look for boards does.
async function btAddFor(d, el) {
  if (!S.bt?.available) { toast(S.bt?.why || 'Bluetooth isn\'t available on this computer.', true); return; }
  S.btFind[d.id] = true;
  draw(true);
  try {
    if (!S.bt.scanning) await commands.bluetoothScan(true);
    for (let i = 0; i < 24; i++) {
      await loadAll('bt', 'btBoards');
      const b = (S.btBoards?.boards || []).find((x) => x.device === d.id);
      if (b) {
        delete S.btFind[d.id];
        if (b.added) { toast(`${d.name} is linked over Bluetooth already.`); return; }
        await btAddBoard(b, el);
        return;
      }
      await new Promise((r) => setTimeout(r, 500));
    }
    toast(`${d.name} didn't show up over Bluetooth. Bring it closer and check Bluetooth is on in its drawer (pull down from the top of its screen).`, true);
  } catch (e) {
    if (e.status !== 401) toast(e.message, true);
  } finally {
    delete S.btFind[d.id];
    draw(true);
  }
}

async function btAddBoard(b, el) {
  const scope = S.btScope[b.id] || 'act';
  let job;
  try {
    if (el) el.disabled = true;
    job = await commands.bluetoothAdd(b.id, scope);
  } catch (e) {
    if (e.status === 409 && e.data.job) job = await queries.job(e.data.job).catch(() => null);
    else if (e.status !== 401) toast(e.message, true);
  } finally {
    if (el && el.isConnected) el.disabled = false;
  }
  if (job && job.id) { putJob(job); S.btAdd[b.id] = job.id; draw(true); }
}

// ---- New board, and any flash in progress --------------------------------------------------

async function nbIdentify() {
  const nb = S.nb;
  nb.step = 2; nb.identity = null; nb.error = null; nb.looking = true;
  draw();
  try {
    nb.identity = await commands.portIdentify(nb.port);
    const id = nb.identity;
    const offers = firmwareOffers(id);
    if (id.board) nb.choice = id.board.board;
    else if (id.source === 'session' && id.local?.length) nb.choice = id.local[0].board;
    else if (offers.length === 1) nb.choice = offers[0].board;
  } catch (e) {
    nb.error = e;
  }
  nb.looking = false;
  if (S.nb === nb) draw();
}

async function nbRegister(p, el) {
  const r = await busy(el, () => commands.portRegister(p.id));
  if (!r) return;
  await load('ports');
  nbIdentify();
}

async function nbInstall(btnEl, offer) {
  const nb = S.nb;
  const body = offer && offer.source === 'local' ? { board: offer.board, version: offer.version, source: 'local' } : { board: nb.choice };
  const job = await busy(btnEl, () => commands.portFlash(nb.port, body));
  if (job && job.id) {
    putJob(job);
    nb.job = job.id;
    location.hash = `#flash/${job.id}`;
  }
}

// retryFlash: a USB install that failed, once more with the same firmware.
async function retryFlash(j, el) {
  const job = await busy(el, () => commands.portFlash(j.port,
    j.source === 'local' ? { board: j.board, version: j.version, source: 'local' } : { board: j.board, version: j.version }));
  if (job?.id) { putJob(job); if (S.nb) S.nb.job = job.id; location.hash = `#flash/${job.id}`; }
}

// ---- the Boards pages: what they read and do --------------------------------------------------

const go = (hash) => { location.hash = hash; };
const syncJobs = () => { for (const j of S.jobList?.jobs || []) putJob(j); };
// What the Boards pages and a board's page share: the Bluetooth adds.
const btProps = () => ({
  bt: S.bt, btBoards: S.btBoards, btAdd: S.btAdd, btFind: S.btFind, btScope: S.btScope,
  btScan, addBoard: btAddBoard, btAddFor,
  setBtScope: (id, v) => { S.btScope[id] = v; draw(); },
  closeAdd: (id) => { delete S.btAdd[id]; draw(true); },
});

const boardsPage = BoardsPage({ el: document.getElementById('boards-body') });
const boardsProps = () => ({
  ...btProps(), tab: S.arg, devices: S.devices, ports: S.ports, system: S.system, settings: S.settings, jobs: S.jobs,
  syncJobs, deviceAction, portAction, go, cancelJob, saveMagic: (magic, el) => patchSettings({ magic }, el),
});

const boardPage = BoardPage({ el: document.getElementById('board-body') });
const boardProps = () => ({
  ...btProps(), id: S.arg, devices: S.devices, settings: S.settings, jobs: S.jobs, files: S.file,
  openWifi: S.open.wifi, openRename: S.open.rename,
  setOpenWifi: (id) => { S.open.wifi = id; }, setOpenRename: (id) => { S.open.rename = id; },
  syncJobs, deviceAction, updateDevice, cancelJob, wifiForm, reload: loadAll, saveMagic: (magic) => patchSettings({ magic }),
  onFile: uploadFile, installFile, closeFile, go, redraw: draw,
});

// "Set up a new board" and a flash in progress share a section: its title
// and its steps (settings.html).
const setupSteps = SetupSteps({ el: $('#nb-steps') });
const newBoardPage = NewBoardPage({ el: document.getElementById('newboard-body'), heading: $('#h-newboard'), steps: setupSteps });
const newBoardProps = () => ({
  nb: S.nb, nbNow: () => S.nb, ports: S.ports, files: S.file,
  identify: nbIdentify, register: nbRegister, install: nbInstall, portAction, reloadPorts: () => load('ports').then(draw),
  onFile: uploadFile, installFile, closeFile, go, redraw: draw,
});
const flashPage = FlashPage({ el: document.getElementById('newboard-body'), heading: $('#h-newboard'), steps: setupSteps });
const flashProps = () => ({ jobId: S.arg, jobs: S.jobs, devices: S.devices, nb: S.nb, cancelJob, retry: retryFlash });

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
  diag: S.diag, system: S.system, connected: connOK, showReport: S.showReport,
  onToggleReport: () => { S.showReport = !S.showReport; draw(); },
  onCopyReport: async (text) => {
    const ok = await copyText(text);
    toast(ok ? 'Copied the report' : 'Couldn\'t copy: use Show and copy it by hand', !ok);
  },
  onRestart: restartService,
  onOpenData: (el) => busy(el, () => commands.openDataFolder()),
});

// ---- About ----------------------------------------------------------------------------------

// The page itself is pages/AboutPage.js; this is what it reads.
const aboutPage = AboutPage({ el: document.getElementById('about-body') });
const aboutProps = () => ({ system: S.system, update: S.update, agents: agentsList(), connected: connOK });

// ---- Map: every agent on one canvas (map.js) ------------------------------------------------

let mapView = null;
const mapRoot = h('div', { class: 'mapwrap' });
const mapTileEls = new Map();

// mapTile: an agent's deck tile for the map, in its look (map.js lookOf). Idle: every colour at
// half chroma (dim), the drawing's own through dimDrawing; it is drawn again at full colour when
// the agent wakes.
function mapTile(a, look) {
  const props = { agent: a, selected: a.id === S.arg, current: a.id === S.arg && S.page === 'home', fx: hatchFx(a) };
  let t = mapTileEls.get(a.id);
  if (!t) { t = AgentTile(props); mapTileEls.set(a.id, t); } else t.update(props);
  const el = t.el;
  const half = look === 'half';
  if ((t.spr.dataset.half || '') !== (half ? t.spr.dataset.pose : '')) {
    if (!half) {
      delete t.spr.dataset.pose;
      t.update(props);
    } else {
      const svg = t.spr.querySelector('svg');
      if (svg) dimDrawing(svg);
    }
    t.spr.dataset.half = half ? t.spr.dataset.pose : '';
  }
  const chip = tileClass(a) === 'wait' ? TERM : chipColor(a);
  t.ch.style.background = half ? dim(chip) : chip;
  return el;
}

// loadMap asks for the map (the deck gives an agent its spot when it joins; a read changes
// nothing). A read asked for while another is on its way runs right after it.
let mapLoading = false;
let mapNext = false;
async function loadMap() {
  if (mapLoading) { mapNext = true; return; }
  mapLoading = true;
  try {
    const m = await queries.deckMap();
    if (S.page === 'map') mapView?.setData(m);
  } catch (e) {
    if (e.status !== 401) toast(`The map didn't load: ${e.message}`, true);
  } finally {
    mapLoading = false;
    if (mapNext) { mapNext = false; loadMap(); }
  }
}

// loadMapSoon: once a second at most, however many agents arrive at once.
let mapSoon = 0;
function loadMapSoon() {
  if (mapSoon) return;
  mapSoon = setTimeout(() => { mapSoon = 0; loadMap(); }, 1000);
}

function drawMap() {
  if (!mapView) {
    mapView = new AgentMap(mapRoot, {
      tile: mapTile, agents: agentsList, api, toast, hasProjects, reload: loadMapSoon,
      // An agent's sidebar opens over the map, on the right; the wall only watches.
      open: (id) => { if (!mapView?.wall && S.page === 'map') location.hash = `#map/${encodeURIComponent(id)}`; },
      wall: (on) => { if (on && barPage() === 'map') closeBar(); },
    });
  }
  if (S.arg && !mapView.sel.has(S.arg)) mapView.select([S.arg], false); // #map/<id>: its tile selected, its sidebar open
  loadMap();
  mapView.render();
  return mapRoot;
}

// ---- Telegram: a bot of yours, linked to one agent ---------------------------------------------
// The page itself is pages/TelegramPage.js; the names and states are in
// rules/telegram.js. What stays here: S.tg (the flow, menus and confirms:
// an agent's page and Home open the page at a step or a row), closing a
// menu on a click elsewhere or Esc, and what Home and an agent's page show.

const tgBridges = () => tgBridgesOf(S.telegram);
const tgAgent = (id) => tgAgentIn(agentsList(), id);
const tgName = (id) => tgNameIn(agentsList(), S.telegram, id);
const tgNameCap = (id) => tgNameCapIn(agentsList(), S.telegram, id);
const tgEnded = (b) => tgEndedIn(agentsList(), b);
const tgOpen = (b) => tgOpenIn(agentsList(), b);

// tgMenuBtn: the Linked button and its menu (molecules/MenuButton.js);
// S.tg.menu is the one open.
const tgMenuBtn = (key, label, items) => MenuButton({ key, label, items, getOpen: () => S.tg.menu, setOpen: (k) => { S.tg.menu = k; } }).el;
document.addEventListener('click', (e) => {
  if (!S.tg?.menu || e.target.closest?.('.tgmenu')) return;
  S.tg.menu = '';
  document.querySelectorAll('.tgmenu .tgmenu-list').forEach((m) => { m.hidden = true; });
  document.querySelectorAll('.tgmenu > .linked').forEach((x) => x.setAttribute('aria-expanded', 'false'));
});
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || !S.tg?.menu) return;
  const b = document.querySelector(`.tgmenu > .linked[data-k="${CSS.escape(S.tg.menu)}"]`);
  S.tg.menu = '';
  document.querySelectorAll('.tgmenu .tgmenu-list').forEach((m) => { m.hidden = true; });
  if (b) { b.setAttribute('aria-expanded', 'false'); b.focus(); }
});

// tgNeeds: what needs you in Telegram, for Home's Needs you: each chat
// waiting for approval and each open alert, with names (this computer only).
function tgNeeds() {
  const out = [];
  for (const b of S.telegram?.bridges || []) {
    for (const c of b.chats || []) if (c.approval !== 'approved') out.push({ b, c, at: c.requestedAt });
    for (const x of b.alerts || []) out.push({ b, x, at: x.alertAt });
  }
  return out.sort((p, q) => Date.parse(p.at || 0) - Date.parse(q.at || 0));
}
// tgNeedCount: the same as a count, from the state every page has.
const tgNeedCount = () => (S.state?.notices || []).reduce((n, x) => n + (x.count || 0), 0);

// tgNeedCard: one of them as a Needs you card; Review opens its row.
function tgNeedCard(n) {
  const review = () => {
    S.tg.focus = n.c ? tgChatKey(n.b, n.c) : `alert:${n.x.key}`;
    location.hash = '#telegram';
  };
  const title = n.c ? 'A new chat wants in' : n.x.key === 'bot' ? 'Many senders are trying to get into your bot' : 'Someone is trying to get into your bot';
  const sub = n.c ? [tgDat(tgChatName(n.c)), ` · ${tgKind(n.c)}`] : n.x.key === 'bot' ? [tgTries(n.x.fails), ' in the last hour'] : [tgDat(n.x.name || tgWho(n.x).id), ` · ${tgTries(n.x.fails)}`];
  return h('div', { class: 'ask tgneed' }, h('span', { class: 'af' }, icon(n.c ? 'send' : 'shield', 30, 1.8), h('i', { 'aria-hidden': 'true' })),
    h('div', { class: 'tgneed-t' }, h('b', { class: n.c ? 'one' : null }, title), h('span', {}, ...sub)),
    h('button', { type: 'button', class: 'btn sm tgreview', 'data-k': `tg-review:${n.c ? tgChatKey(n.b, n.c) : n.x.key}`, onclick: review }, 'Review'));
}

// The page itself; this is what it reads and does.
const telegramPage = TelegramPage({ el: document.getElementById('telegram-body') });
const telegramProps = () => ({
  telegram: S.telegram, error: S.errors.telegram, agents: agentsList(), ordered: bySlot(), flow: S.tg, machine: machine(),
  drawFace: setFace, busy, reload: loadAll, redraw: draw, copy: copied, retry: () => refresh(true),
});

// ---- Telegram on an agent's page and on Home -------------------------------------------------

// tgHere: the agent page's Telegram row, in TG-02's four states: linked
// here; no bot sends here; picking the bridge; and the confirm that names
// both agents when the bot moves.
const tgPaired = () => tgBridges().filter((b) => b.on && b.userId);
function tgHere(holder, a) {
  const list = tgPaired();
  const st = S.tg.here?.id === a.id ? S.tg.here : null;
  const key = JSON.stringify([a.id, a.status, list.map((b) => [b.id, b.agent, b.bot, b.userName]), st, S.tg.menu.startsWith('tg-here:') ? S.tg.menu : '']);
  if (holder.dataset.key === key) return;
  holder.dataset.key = key;
  const set = (v) => { S.tg.here = v ? { id: a.id, ...v } : null; tgHere(holder, agentsList().find((x) => x.id === a.id) || a); };
  if (!list.length || a.status === 'exited') { holder.replaceChildren(); holder.hidden = true; return; }
  holder.hidden = false;
  const here = list.find((b) => b.agent === a.id);
  const link = async (b, el) => {
    const r = await busy(el, () => commands.telegram('link', { bridge: b.id, agent: a.id }), (x) => `${tgBot(b)} → ${agentName(a)}${x.delivered ? `: ${plural(x.delivered, 'held batch', 'held batches')} delivered` : ''}`);
    if (r) { await load('telegram'); set(null); }
  };
  const pickBridge = (b, el) => (b.agent && tgOpen(b) ? set({ mode: 'confirm', bridge: b.id }) : link(b, el));
  let kids;
  if (st?.mode === 'confirm') {
    const b = list.find((x) => x.id === st.bridge);
    if (!b) { set(null); return; }
    kids = h('div', { class: 'tgherebox' }, h('span', { class: 'eyebrow acc2' }, `Link ${tgBot(b)} here?`),
      h('p', { class: 'txt' }, `${tgBot(b)} sends to `, h('b', { class: 'mono w' }, tgName(b.agent)), ` now. After this, what ${tgUser(b)} sends goes to ${agentName(a)} instead. Nothing already sent moves.`),
      tgActs(btn(`Keep ${tgName(b.agent)}`, () => set(null), '', { 'data-k': 'tg-keep' }), btn('Link here', (e) => link(b, e.currentTarget), 'p', { 'data-k': 'tg-here-yes' })));
  } else if (st?.mode === 'unlink' && here) {
    kids = h('div', { class: 'tgherebox' }, h('span', { class: 'eyebrow acc2' }, 'Unlink'),
      h('p', { class: 'txt' }, `Unlink ${tgBot(here)} from ${agentName(a)}? The bot stays paired. Until you link it again, what ${tgUser(here)} sends is held and the bot says so.`),
      tgActs(btn('Keep it', () => set(null), '', { 'data-k': 'tg-keep' }), btn('Unlink', async (e) => {
        if (await busy(e.currentTarget, () => commands.telegram('unlink', { bridge: here.id }), `${tgBot(here)} unlinked`)) { await load('telegram'); set(null); }
      }, 'd', { 'data-k': 'tg-unlink-yes' })));
  } else if (st?.mode === 'pick') {
    const group = h('div', { class: 'opts', role: 'radiogroup', 'aria-label': 'Bridge' });
    list.forEach((b, i) => group.append(h('button', {
      type: 'button', class: 'opt p', role: 'radio', 'aria-checked': i ? 'false' : 'true', tabindex: i ? '-1' : '0', 'data-k': `tg-bridge:${b.id}`,
      onclick: (e) => pickBridge(b, e.currentTarget), onkeydown: (e) => radioKeys(e, group, null),
    }, h('span', { class: 'k' }, String(i + 1)), h('span', {}, tgBot(b)), h('span', { class: 'h' }, b.agent ? `now → ${tgName(b.agent)}` : 'not linked'))));
    kids = h('div', { class: 'tgherebox tight' },
      h('div', { class: 'tgline' }, h('span', { class: 'eyebrow mut' }, 'Link Telegram here · pick a bridge'),
        h('button', { type: 'button', class: 'btn link mut small sp', 'data-k': 'tg-here-cancel', onclick: () => set(null) }, 'Cancel')),
      group,
      h('div', { class: 'tgslot sm', 'aria-disabled': 'true' }, h('span', {}, '+ another bot'), h('span', { class: 'sub' }, 'later')));
  } else if (here) {
    kids = row(`${tgBot(here)} sends here`, `What ${tgUser(here)} sends arrives as one prompt per burst.`,
      tgMenuBtn(`tg-here:${here.id}`, `Linked · ${tgBot(here)}`, [
        { text: 'Link to another agent…', run: () => { Object.assign(S.tg, { relink: here.id, all: false, step: 0 }); location.hash = '#telegram'; } },
        { text: `Open ${tgBot(here)}`, href: '#telegram' },
        { text: 'Unlink', bad: true, run: () => set({ mode: 'unlink' }) },
      ]), { name: true, cls: 'tghere', pic: h('span', { class: 'ico acc' }, icon('send', 16, 1.8)) });
  } else {
    const b = list[0];
    kids = row('No bot sends here', list.length > 1 ? `${plural(list.length, 'bot')} send to other agents.` : b.agent ? `${tgBot(b)} sends to ${tgName(b.agent)} now.` : `${tgBot(b)} isn't linked to an agent.`,
      h('button', { type: 'button', class: 'btn sm', 'data-k': 'tg-here', onclick: () => set({ mode: 'pick' }) }, icon('link', 16, 1.8), 'Link Telegram here'),
      { name: true, cls: 'tghere', pic: h('span', { class: 'ico' }, icon('send', 16, 1.8)) });
  }
  holder.replaceChildren(kids);
  const focus = holder.querySelector('[data-k="tg-here-yes"], [data-k^="tg-bridge:"], [data-k="tg-unlink-yes"]');
  if (st && focus) focus.focus({ preventScroll: true });
}

// tgHeldCards: Home's Ready for you: a bridge holding messages. Home only
// offers to link them; dropping is on the Telegram page.
function tgHeldCards() {
  return tgBridges().filter((b) => b.held).map((b) => {
    const n = b.heldMessages || b.held;
    const a = tgAgent(b.agent);
    const at = hhmm(new Date(a?.status === 'exited' && a.statusSince ? a.statusSince : b.heldSince || Date.now()));
    const why = tgEnded(b) ? `${tgNameCap(b.agent)} ended at ${at}.` : `${tgBot(b)} was unlinked at ${at}.`;
    return rcard(icon('send', 16, 1.8), 'Held', `${tgBot(b)} holds ${plural(n, 'message')}`, `${why} Link the bot to an agent to deliver ${n === 1 ? 'it' : 'them'}.`, [
      btn('Link to an agent', () => { Object.assign(S.tg, { relink: b.id, all: false, step: 0, confirm: null }); location.hash = '#telegram'; }, 'p', { 'data-k': `tg-held:${b.id}` }),
    ], 'held');
  });
}

// ---- pages and routing ------------------------------------------------------------------------

// Every page, registered with the router (pages/router.js): where it draws,
// what it reads first (needs) and what it shows when it can (extras).
const router = Router({ frame, sidebar });
const BOARD_READS = { needs: ['devices', 'ports', 'settings'], extras: ['bt', 'btBoards', 'jobList'] };
router.add('home', home.route);
router.add('map', { body: 'map-body', draw: drawMap, needs: ['state'], extras: ['projects'] });
router.add('agent', { body: 'agent-body', draw: drawAgent, needs: ['state'], extras: ['accounts', 'telegram'], nav: 'home', top: false, back: '#home' });
router.add('start', { body: 'start-body', view: startPage, props: startProps, needs: ['projects', 'agents', 'state', 'live'], nav: 'home', top: false, back: '#home' });
router.add('general', { body: 'general-body', view: generalPage, props: generalProps, needs: ['settings'], still: true });
router.add('agents', { body: 'agents-body', view: agentsPage, props: agentsProps, needs: ['agents', 'live', 'settings'], extras: ['mcp', 'projects', 'state', 'cpu', 'system'] });
router.add('telegram', { body: 'telegram-body', view: telegramPage, props: telegramProps, needs: ['state'], extras: ['telegram'] });
router.add('boards', { body: 'boards-body', view: boardsPage, props: boardsProps, ...BOARD_READS });
// A board on the network is under Network in the menu.
router.add('board', {
  body: 'board-body', view: boardPage, props: boardProps, ...BOARD_READS,
  nav: (arg) => ((S.devices?.devices || []).find((x) => x.id === arg)?.kind === 'network' ? 'network' : 'boards'),
});
router.add('newboard', { body: 'newboard-body', view: newBoardPage, props: newBoardProps, needs: ['ports', 'devices'], nav: 'boards' });
router.add('flash', { body: 'newboard-body', view: flashPage, props: flashProps, needs: ['devices', 'ports'], section: 'newboard', nav: 'boards' });
router.add('network', { body: 'network-body', view: networkPage, props: networkProps, needs: ['settings', 'devices'], extras: ['bt'] });
router.add('updates', { body: 'updates-body', view: updatesPage, props: updatesProps, needs: ['update', 'devices'], extras: ['jobList'] });
router.add('troubleshoot', { body: 'troubleshoot-body', view: troubleshootPage, props: troubleshootProps, needs: ['diag', 'system'] });
router.add('about', { body: 'about-body', view: aboutPage, props: aboutProps, needs: ['system', 'update', 'state'], still: true });
router.add('kit', { body: 'kit-body', draw: () => KitPage().el, top: false, still: true });

// draw redraws the open page. The timer's redraw (force false) leaves a page
// alone while you type in it; a redraw after your own action doesn't.
function draw(force = true) {
  const page = S.page;
  // Panel view has no menu on the left: the pet's view takes the full width
  document.documentElement.classList.toggle('panelmode', !!S.panel && page === 'home');
  const { body: id, draw: fn, view, props } = router.page(page);
  const err = firstError(page);
  if (err) {
    if (err.status === 401) return;
    render(id, () => errorBox(err.status === 0 ? "The service isn't answering. It may be restarting: this page tries again by itself." : err.message, () => refresh(true)));
    return;
  }
  if (router.needs(page).some((n) => !S[n])) return;
  // The map is one live element: the page's timer must not take it out and put it back (that
  // drops its focus and a drag in progress). Its own events keep it current.
  if (page === 'map' && mapView && mapRoot.isConnected) {
    if (force) loadMap(); // opened again, or after your own action
    mapView.render();
    return;
  }
  if (view) view.update({ ...props(), force });
  else render(id, fn, force);
}

// route opens the page the address names: the page's own state first, then
// the frame (router.show), then its data, then it draws.
async function route(initial) {
  const [page, arg] = parseHash(location.hash);
  // On Home, a tile only opens or swaps the sidebar: the deck stays as it is.
  if (!initial && page === 'home' && S.page === 'home' && arg !== S.arg && home.shown()) {
    const opening = !S.arg && arg;
    S.arg = arg;
    if (S.panel) home.updatePanel(); else updateDeck();
    if (opening) bar?.details?.focus();
    else if (!arg) document.querySelector(`.tile[data-id="${CSS.escape(bar?.id || '')}"]`)?.focus({ preventScroll: true });
    return;
  }
  // On the map the same: the sidebar opens, swaps or closes over it, and the map keeps its place.
  if (!initial && page === 'map' && S.page === 'map' && arg !== S.arg && mapView && mapRoot.isConnected) {
    S.arg = arg;
    if (arg && !(mapView.sel.size === 1 && mapView.sel.has(arg))) mapView.select([arg], false);
    syncBar();
    if (!arg) mapView.cv.focus({ preventScroll: true });
    return;
  }
  const changed = page !== S.page || arg !== S.arg;
  S.page = page; S.arg = arg;
  if (page === 'newboard' && (!S.nb || S.nb.port !== arg)) S.nb = { port: arg, step: 1, choice: '' };
  if (changed) { S.open = { wifi: '', rename: '' }; agentsPage.leave(); networkPage.leave(); S.confirmLoginOff = false; agentView = null; Object.assign(S.tg, { menu: '', confirm: null, here: null }); if (page !== 'telegram') S.tg.relink = ''; }
  if (page !== 'start') startPage.leave();
  if (page !== 'home') S.panel = false; // Panel view is a way to see Home
  const section = router.show(page, arg);
  drawTop();
  if (changed) frame.toTop();
  if (page === 'flash' && arg && !S.jobs[arg]) {
    try { S.jobs[arg] = await queries.job(arg); } catch (e) { S.errors.job = e; }
  }
  await loadAll(...router.needs(page), ...router.extras(page));
  if (page === 'agents') await agentsPage.loadToday();
  draw();
  syncBar();
  if (page === 'agents' && ['projects', 'cpu', 'cpu-top'].includes(arg)) document.getElementById(arg)?.scrollIntoView({ block: 'start' });
  if (changed && !initial) frame.focusHeading(section);
}

// refresh reloads the open page's data now and then (boards come and go,
// agents start waiting).
async function refresh(force) {
  if (document.hidden && !force) return;
  const page = S.page;
  if (!page) return;
  const [sys] = await Promise.all([load('system'), load('state')]);
  if (S.errors.system?.status === 404) {
    frame.update({ notice: 'This service is too old for Settings: update agents deck.' });
    return;
  }
  showSystem(sys);
  const busyUI = (page === 'telegram' && (S.tg.menu || S.tg.checking)) || S.open.wifi || S.open.rename || agentsPage.editing() || networkPage.editing() || S.confirmLoginOff;
  if (!force && (busyUI || router.page(page)?.still)) return;
  await loadAll(...router.needs(page), ...router.extras(page));
  if (page === 'agents') await agentsPage.loadToday();
  if (page !== S.page) return;
  if ((page === 'home' && home.deckShown()) || (page === 'agent' && agentView)) updateDeck();
  else draw(false);
}

// While it looks for boards over Bluetooth, the list follows every 2 seconds.
setInterval(async () => {
  if (document.hidden || S.page !== 'boards' || S.arg !== 'add' || !S.bt?.scanning) return;
  await loadAll('bt', 'btBoards');
  if (S.page === 'boards') draw(false);
}, 2000);

// ---- the deck's live state -----------------------------------------------------------------

// The service sends its whole state on every change (/v1/events, through
// data/events.js); the deck, an agent's page and the counts follow it, at
// most once a frame.
let stateQueued = false;
deckEvents.on('state', (state) => {
  S.state = state;
  if (S.state?.server?.time) setSkew(Date.parse(S.state.server.time) - Date.now());
  if (stateQueued) return;
  stateQueued = true;
  requestAnimationFrame(() => {
    stateQueued = false;
    showSystem(S.system);
    if (['home', 'agent'].includes(S.page) && !S.panel) updateDeck();
    else if (S.page === 'map') { mapView?.render(); syncBar(); }
    else if (S.page === 'home' && S.panel) home.updatePanel();
  });
});
deckEvents.on('traffic', (m) => { // one message between agents: a comet on its line
  if (S.page !== 'map' || !mapView) return;
  try { mapView.comet(m); } catch (x) { /* ignore */ }
});
deckEvents.on('map', (m) => { // the links or the positions changed
  if (S.page !== 'map' || !mapView) return;
  try { mapView.setData(m); } catch (x) { /* ignore */ }
});

// Keys on the deck: Esc goes back to the tiles, 1 to 9 answer the agent
// that asks; Home's own (Esc leaves Panel view, ← and → turn the deck's
// pages) are pages/HomePage.js's.
document.addEventListener('keydown', (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '');
  if (e.key === 'Escape') {
    if (S.page === 'home' && S.arg && petOpen()) { openPet(false); return; } // the pet: back to the chat
    if (S.page === 'home' && S.arg && (!typing || bar?.el.contains(document.activeElement))) { document.activeElement?.blur(); closeBar(); return; }
    if (home.key(e, typing)) return;
    const back = router.page(S.page)?.back;
    if (back && !typing) location.hash = back;
    return;
  }
  // A digit is taken only while the agent asks: answer says so.
  if (!typing && S.page === 'agent' && agentView?.details && /^[1-9]$/.test(e.key) && agentView.details.answer(e.key)) e.preventDefault();
  if (!typing && barPage() && bar?.id && bar.details && /^[1-9]$/.test(e.key) && bar.details.answer(e.key)) e.preventDefault();
  if (!typing && barPage() && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) { e.preventDefault(); barStep(e.key === 'ArrowRight' ? 1 : -1); return; }
  home.key(e, typing);
});

// Esc with the sidebar open over the map: the pet goes back to the chat, then the sidebar closes.
// It runs before the map's own keys, so the map keeps its selection.
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || e.metaKey || e.ctrlKey || e.altKey || barPage() !== 'map' || mapView?.wall) return;
  const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '');
  if (typing && !bar?.el.contains(document.activeElement)) return;
  if (mapRoot.querySelector('.mapmenu:not([hidden]), .mappick:not([hidden])')) return; // the map's menu closes first
  e.stopPropagation();
  if (petOpen()) { openPet(false); return; }
  closeBar();
}, true);

// ---- live job progress -----------------------------------------------------------------------

adminEvents.on('system', (sys) => { try { showSystem(sys); setConn(true); } catch (x) { /* ignore */ } });
// A chat asked, was approved or denied, or an alert opened or closed.
adminEvents.on('telegram', async () => { await Promise.all([load('telegram'), load('state')]); showSystem(S.system); if (['telegram', 'home'].includes(S.page)) draw(true); });
adminEvents.on('job', (j) => {
  putJob(j);
  if (S.page === 'flash' && S.arg === j.id) draw();
  if ((S.page === 'boards' || S.page === 'board') && j.device && j.state === 'running') draw(false);
  if (j.kind === 'bluetooth-add' && (S.page === 'boards' || S.page === 'board') && Object.values(S.btAdd).includes(j.id)) draw(true);
  if (j.kind === 'app-update' && j.state === 'failed') toast(`The update didn't install: ${j.error}`, true);
  if ((S.page === 'updates' || S.page === 'home') && j.kind === 'app-update') draw(true);
  if (j.state !== 'running' && ['boards', 'board', 'updates', 'home'].includes(S.page)) refresh(true);
});

// ---- start ------------------------------------------------------------------------------------

let folded = false;
try { folded = localStorage.getItem('settings.sidebar') === 'folded'; } catch (e) { folded = false; }
setFolded(folded);

window.addEventListener('hashchange', () => route(false));
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(true); });
setInterval(() => refresh(false), 4000);

(async () => {
  const [sys] = await Promise.all([load('system'), load('state')]);
  if (S.errors.system?.status === 404) frame.update({ notice: 'This service is too old for Settings: update agents deck.' });
  showSystem(sys);
  if (new URLSearchParams(location.search).has('panel')) S.panel = true;
  await route(true);
  adminEvents.open();
  deckEvents.open();
})();
