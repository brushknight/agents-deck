// HomePage: Home, the deck (#home): the agents as tiles in pages of 16 (the
// wall panel's 4 x 4), what needs you and what is ready for you. A tile
// opens the agent in the sidebar (#home/<id>); a free spot starts one. The
// tiles follow the service's live state (/v1/events). Drag a tile onto
// another (they swap) or onto a free spot: the service keeps the order, so
// the boards follow.
//
// More ways to see Home: By project (a section per project, the switch
// over the tiles; this browser remembers it), By machine (a section per
// machine, once the workspace has more than one), and Panel view (the page as
// the wall panel draws it, for a spare screen, with the "Needs you" screen
// one step left of the first page).
//
// HomePage(ctx): the page reads what pages/app.js has read through
// data/queries.js, and keeps the browser to it:
//   store            what the pages have read (S): state, system, update,
//                    devices, ports, projects, live, accounts, machines,
//                    settings; page, arg, panel
//
// In a workspace of more than one machine (rules/machines.js), every tile
// and Needs you row has its machine's letter, a machine out of reach greys
// its agents' tiles (one that asks stays in Needs you, its letter grey and
// the row saying so), and a banner over Home says so; another when it is
// back.
//   agents()         the agents in the deck's state
//   load, loadAll    read again
//   redraw()         draw the open page again
//   updateDeck()     the deck, the sidebar and an agent's page follow the state
//   syncBar()        the agent sidebar (pages/app.js) follows the address
//   fx(a)            an agent's egg bursting, its pet popping in
//   busy, toast      a button busy while it acts; a note at the bottom
//   connected()      the service answers
//   prefs            { read(), write(v) }: what this browser remembers for Home
//   viewport()       { width, height }: the window
//   dropPanelAddress()   leaving Panel view takes ?panel off the address
//   cpu              the CPU guard (the Agents page): now(), second(c), block()
//   boardScreen(d, size)   a board's screen picture (Boards)
//   telegram         needs(), needCard(n), heldCards() (Telegram)
//   projectFace(p)   a project's face (Start an agent)
// Returns { route, update, updatePanel, shown, deckShown, order, key,
// fitDeck, fitPanel, machinesChanged }: route is what router.add takes.

import { h, put } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { petNode, critter } from '../atoms/sprite.js';
import { Button } from '../atoms/Button.js';
import { ChoiceGroup } from '../molecules/ChoiceGroup.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { ReadyRow } from '../molecules/ReadyRow.js';
import { AgentTile } from '../organisms/AgentTile.js';
import { DeckGrid } from '../organisms/DeckGrid.js';
import { ProjectGroups } from '../organisms/ProjectGroups.js';
import { PageBars } from '../organisms/PageBars.js';
import { NeedsYouList } from '../organisms/NeedsYouList.js';
import { ReadyList } from '../organisms/ReadyList.js';
import { UsageCorner } from '../organisms/UsageCorner.js';
import { SummaryStrip } from '../organisms/SummaryStrip.js';
import { PanelHead } from '../organisms/PanelHead.js';
import { PanelLayout } from '../templates/PanelLayout.js';
import { MachineBanner } from '../organisms/MachineBanner.js';
import { TOOL_NAMES, agentName, asksYou } from '../rules/agent.js';
import { plural } from '../rules/words.js';
import { say } from '../rules/formats.js';
import { ago } from '../rules/time.js';
import { visibleLimits } from '../rules/limits.js';
import { boardsWaiting } from '../rules/ready.js';
import { appUpdate } from '../rules/updates.js';
import { SPOTS, NEEDS, bySlot, pageCount, pageOf, needsYouSpots } from '../rules/deckPages.js';
import { groupKey as projectKey, hasProjects, projectGroups, homeFilter } from '../rules/projectGroups.js';
import { multiMachine, machineOf, colorOf, machineList, machineGroups, awayWord, awayMachines, cameBack } from '../rules/machines.js';
import { now } from '../rules/clock.js';
import { ORANGE, BLACK, DIM, GROUND } from '../art/colors.js';
import * as commands from '../data/commands.js';

export function HomePage(ctx) {
  const S = ctx.store;
  const agents = ctx.agents;
  // Home's short calls to the shared building blocks (atoms/, molecules/).
  const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
  const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
  const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
  const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
  const blk = (...rows) => Block({ rows }).el;
  const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;

  // The page shown (S.deckPage once), and the side the tiles slide in from
  // after a turn (1, -1; 0 once they have).
  let deckPage = 0;
  let slide = 0;

  // ---- Home by project ----
  // Home shows the tiles as the deck has them (All: pages of 16, the default)
  // or under their project (By project: a header per project, No project last,
  // and a chip per project to show only that one). This browser remembers both.
  let homePref = { view: 'all', filter: 'all' };
  const saved = ctx.prefs.read();
  if (saved && ['all', 'project', 'machine'].includes(saved.view)) homePref = { view: saved.view, filter: typeof saved.filter === 'string' ? saved.filter : 'all' };
  function setHomePref(patch) {
    homePref = { ...homePref, ...patch };
    ctx.prefs.write(homePref);
  }
  const projectsNow = () => S.projects?.projects;
  const someProjects = () => hasProjects(projectsNow(), agents());
  // ---- machines ----
  const multi = () => multiMachine(S.machines, agents());
  const away = () => awayWord(S.machines);
  // machineFor: the machine an agent runs on, for its letter; null on a
  // deck of one machine. Its colour comes with the agent, from the service.
  const machineFor = (a) => (multi() ? { name: machineOf(a, S.machines), color: colorOf(a.machineColor), away: a.reachable === false ? away() : '' } : null);

  // homeView: what Home groups by now: 'project', 'machine' or 'all'.
  const homeView = () => (homePref.view === 'project' && someProjects() ? 'project' : homePref.view === 'machine' && multi() ? 'machine' : 'all');
  const groupKey = (a) => (homeView() === 'machine' ? `m:${machineOf(a, S.machines)}` : projectKey(a));
  const homeGroups = () => (homeView() === 'machine' ? machineGroups(S.machines, agents()) : projectGroups(projectsNow(), agents()));
  // byProject: Home's grid is grouped now, by project or by machine (the
  // panel view and the agent page's small deck keep their pages).
  const byProject = () => homeView() !== 'all' && S.page === 'home' && !S.panel;

  // ---- tiles ----
  // Home's tile per agent, kept and updated in place, so its critter keeps
  // moving; one element sits in one place (the grid, a project, the panel).
  const tiles = new Map();
  // tileFor: Home's tile for a. It takes the agent only, so it is safe as a
  // callback (agents.map(tileFor)): map passes an index and the array too.
  const tileFor = (a) => {
    const props = { agent: a, selected: a.id === S.arg, current: a.id === S.arg && S.page === 'home', fx: ctx.fx(a), machine: machineFor(a), away: away() };
    let t = tiles.get(a.id);
    if (!t) {
      t = AgentTile({ ...props, drag: wireDrag });
      tiles.set(a.id, t);
    } else t.update(props);
    return t.el;
  };

  // Drag a tile onto another (they swap) or onto a free spot. By project, a
  // tile swaps only with another in its project (there are no free spots there).
  let dragId = null;
  const canDrop = (id) => {
    if (!dragId || dragId === id) return false;
    if (!byProject()) return true;
    const of = (x) => agents().find((a) => a.id === x);
    return !!id && groupKey(of(dragId) || {}) === groupKey(of(id) || {});
  };
  function wireDrag(el, id) {
    el.addEventListener('dragstart', (e) => { dragId = id; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', id); });
    el.addEventListener('dragend', () => { dragId = null; document.querySelectorAll('.tile.drop').forEach((x) => x.classList.remove('drop')); });
    wireDrop(el, null, id);
  }
  function wireDrop(el, slot, id) {
    el.addEventListener('dragover', (e) => { if (canDrop(id)) { e.preventDefault(); el.classList.add('drop'); } });
    el.addEventListener('dragleave', () => el.classList.remove('drop'));
    el.addEventListener('drop', async (e) => {
      e.preventDefault();
      el.classList.remove('drop');
      const target = slot ?? agents().find((a) => a.id === id)?.slot;
      if (!canDrop(id) || target == null) return;
      try { await commands.agentMove(dragId, target); } catch (ex) { if (ex.status !== 401) ctx.toast(ex.message, true); }
      await ctx.load('state');
      ctx.updateDeck();
    });
  }

  // homeBar: over the tiles: All, By project or By machine, and grouped a
  // chip per group (No project too) with its count.
  function homeBar() {
    if (!someProjects() && !multi()) return null;
    const views = [{ value: 'all', text: 'All' }];
    if (someProjects()) views.push({ value: 'project', text: 'By project' });
    if (multi()) views.push({ value: 'machine', text: 'By machine' });
    const view = seg('Show', views, homeView(),
      (v) => { setHomePref({ view: v }); ctx.updateDeck(); deck?.bar.querySelector('[aria-checked="true"]')?.focus(); }, { key: 'home-view' });
    if (homeView() === 'all') return [view];
    const groups = homeGroups();
    const cur = homeFilter(groups, homePref.filter);
    const chipBtn = (key, text, n) => h('button', {
      type: 'button', class: `chip fchip${cur === key ? ' fill' : ''}`, 'aria-pressed': cur === key ? 'true' : 'false', 'data-k': `home-filter:${key}`,
      onclick: () => { setHomePref({ filter: key }); ctx.updateDeck(); },
    }, `${text} ${n}`);
    return [view, h('div', { class: 'chips', role: 'group', 'aria-label': 'Show the agents of' },
      chipBtn('all', 'All', agents().length), ...groups.map((g) => chipBtn(g.key, g.name, g.agents.length)))];
  }

  // Home's order of agents, for stepping through them with ← →.
  const order = () => (byProject() ? homeGroups().flatMap((g) => g.agents) : bySlot(agents()));

  const hotPage = (p) => agents().some((a) => asksYou(a) && pageOf(a) === p);

  // ---- the side column: Needs you, Ready for you, Usage ----

  const rrow = (vis, eyebrow, title, href, onclick) => ReadyRow({ vis, eyebrow, title, href, onclick }).el;

  function readyRows() {
    const sys = S.system || {};
    const u = S.update || {};
    const rows = [];
    if (appUpdate(u) && S.laterUpdate !== u.version) rows.push(rrow(h('span', { class: 'mono p vv' }, u.version), u.state === 'ready' ? 'Update' : 'Update out', `agents deck ${u.version}`, '#updates'));
    for (const d of (S.devices?.devices || []).filter((x) => x.state === 'waiting')) rows.push(rrow(ctx.boardScreen(d, 'xs'), 'Wants to join', d.name, `#board/${encodeURIComponent(d.id)}`));
    for (const p of (S.ports?.ports || []).filter((x) => x.state === 'new')) rows.push(rrow(icon('usb', 18, 1.8), 'New USB port', p.likely === 'esp32-usb' || p.likelyName ? 'ESP32 board' : p.id, `#new-board/${encodeURIComponent(p.id)}`));
    if (sys.firmware_updates) rows.push(rrow(icon('board', 18, 1.8), 'Board firmware', sys.firmware_updates === 1 ? 'One board can update' : `${say(sys.firmware_updates)} boards can update`, '#updates'));
    // An egg ready to hatch: opening its agent hatches it.
    for (const a of agents().filter((x) => x.pet?.ready)) {
      const egg = h('span', { class: 'spr pet' });
      egg.append(petNode(a.pet, { hat: a.hat, still: true }).node);
      rows.push(rrow(egg, 'An egg is ready', `${agentName(a)}: open it to see it hatch`, `#home/${encodeURIComponent(a.id)}`));
    }
    rows.push(...ctx.telegram.heldCards());
    return rows;
  }

  // usage: every account's limits, in the side column.
  function usage() {
    const ls = visibleLimits(S.state?.limits);
    return ls.length ? UsageCorner({ limits: ls, accounts: S.accounts, agents: agents() }).el : null;
  }

  function strip() {
    const sys = S.system || {};
    const need = agents().filter(asksYou).length;
    const u = S.update || {};
    const nUpd = (appUpdate(u) && S.laterUpdate !== u.version ? 1 : 0) + (sys.firmware_updates || 0);
    const jump = (id) => (e) => { e.preventDefault(); document.getElementById(id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); };
    const c = ctx.cpu.now();
    return SummaryStrip({
      cpu: c ? { percent: c.percent, busy: c.busy, second: ctx.cpu.second(c) } : null,
      need, needHref: need ? `#home/${encodeURIComponent(agents().find(asksYou).id)}` : '#home',
      updates: nUpd, onUpdates: nUpd && S.page === 'home' ? jump('ready') : null,
      boards: boardsWaiting(sys), ok: ctx.connected(), version: sys.version,
    }).el;
  }

  // ---- the deck ----

  // The deck's parts while Home is open; update fills them from the state.
  let deck = null;

  function drawHome() {
    if (S.panel) return drawPanel();
    const list = agents();
    if (!list.length && S.state) return drawEmptyDeck();
    const grid = DeckGrid({ cls: 'grid4', label: 'Agents' });
    const groups = ProjectGroups();
    const bar = h('div', { class: 'homebar' });
    const pager = PageBars({ cls: 'pager' });
    const side = h('div', { class: 'deckside' });
    deck = { grid, groups, bar, pager, side, strip: h('div', { class: 'stripwrap' }) };
    fillDeck();
    return [h('h1', { class: 'sr' }, 'Home'), deck.strip, h('div', { class: 'deckrow' }, h('div', { class: 'deckmain' }, bar, grid.el, groups.el, pager.el), side)];
  }

  // update: Home follows the state (pages/app.js updateDeck calls it).
  function update() {
    if (S.page !== 'home' || !deck || !deck.grid.el.isConnected) { if (S.page === 'home') ctx.redraw(); return; }
    if (!agents().length) { ctx.redraw(); return; }
    fillDeck();
  }

  function fillDeck() {
    const pages = pageCount(agents());
    deckPage = Math.max(0, Math.min(deckPage || 0, pages - 1)); // the Needs you screen is Panel view's
    const grouped = byProject();
    const bar = homeBar();
    deck.bar.hidden = !bar;
    if (bar) put(deck.bar, ...bar);
    deck.grid.el.hidden = grouped;
    deck.groups.el.hidden = !grouped;
    const viewSeg = seg('View', [{ value: 'grid', text: 'Grid' }, { value: 'panel', text: 'Panel' }], 'grid', (v) => { if (v === 'panel') { S.panel = true; ctx.redraw(); document.activeElement?.blur(); } }, { key: 'view' });
    if (grouped) {
      deck.grid.update({ off: true });
      const groups = homeGroups();
      deck.groups.update({ groups, filter: homeFilter(groups, homePref.filter), tile: tileFor, away: away() });
      const n = deck.groups.el.querySelectorAll('.tile').length;
      deck.pager.update({ lead: [h('span', { class: 'sub' }, `${plural(n, 'agent')}${n < agents().length ? ` of ${agents().length}` : ''}`), h('span', { class: 'sp' }), viewSeg] });
    } else {
      deck.groups.update({ off: true });
      deck.grid.update({ agents: agents(), page: deckPage, tile: tileFor, drop: wireDrop, slide });
      slide = 0;
      const onPage = agents().filter((a) => pageOf(a) === deckPage).length;
      deck.pager.update({
        lead: [h('span', { class: 'kl' }, 'Page')],
        pages: pages + (onPage === SPOTS && deckPage === pages - 1 ? 1 : 0), current: deckPage, hot: hotPage, sayHot: true, onPage: goPage,
        tail: [h('span', { class: 'sub' }, `${plural(onPage, 'agent')}${onPage < SPOTS ? ` · ${SPOTS - onPage} free` : ''}`), h('span', { class: 'sp' }), viewSeg],
      });
    }
    const lost = agents().filter((a) => a.lost);
    put(deck.strip, ...banners(), strip(), ctx.cpu.block(), lost.length ? h('div', { class: 'blk lostbar' }, h('div', { class: 'row thin' },
      h('span', { class: 'txt grow' }, `${lost.length === 1 ? 'One agent was' : `${say(lost.length)} agents were`} lost with tmux. Restore brings ${lost.length === 1 ? 'it' : 'them'} back where ${lost.length === 1 ? 'it' : 'they'} stopped.`),
      btn('Restore all', (e) => ctx.busy(e.currentTarget, async () => { await commands.restoreAll(); await ctx.load('state'); ctx.updateDeck(); }, 'Restoring'), 'p', { 'data-k': 'restore-all' }))) : null);
    const need = agents().filter(asksYou);
    const tgn = ctx.telegram.needs();
    const ready = readyRows();
    const needsSec = NeedsYouList({
      id: 'needs', title: 'Needs you', agents: need, cards: tgn.map(ctx.telegram.needCard), empty: 'When an agent asks for a yes or a pick, it shows up here.',
      href: (a) => `#${S.page === 'home' ? 'home' : 'agent'}/${encodeURIComponent(a.id)}`, fx: ctx.fx, machine: machineFor,
    }).el;
    const count = need.length + tgn.length;
    const readySec = ReadyList({ rows: ready }).el;
    const title = count ? h('p', { class: 'serif big' }, `${say(count)} need`, count === 1 ? 's ' : ' ', h('em', {}, 'you.'))
      : h('p', { class: 'serif big' }, 'Nothing needs ', h('em', {}, 'you.'));
    put(deck.side, title, needsSec, readySec, usage());
  }

  // ---- a machine out of reach, and back ----
  // dismissed: Do nothing on a machine's banner hides it until its next
  // absence (by the time it went). backs: the machines that came back while
  // the page was open, until OK.
  const dismissed = new Map();
  let backs = [];
  let seen = null; // the machines' list as last compared

  // machinesChanged: compares the machines' list with the one seen last
  // (pages/app.js calls it on the machines event, and Home before it draws,
  // whoever read the list): who came back gets a note.
  function machinesChanged() {
    const before = seen, after = S.machines;
    if (before === after) return;
    seen = after;
    for (const b of cameBack(before, after)) {
      backs = [...backs.filter((x) => x.name !== b.name), { ...b, at: new Date(now()).toISOString() }];
      dismissed.delete(b.name);
    }
    const gone = new Set(awayMachines(after).map((m) => m.name));
    backs = backs.filter((b) => !gone.has(b.name)); // away again: its banner says so instead
  }

  function banners() {
    machinesChanged();
    // Another machine's deck is on screen: this machine's own workspace
    // news waits until the view is left.
    if (!multi() || S.viewing) return [];
    const offer = (S.settings?.onAway || 'ask') === 'ask';
    const out = awayMachines(S.machines).filter((m) => dismissed.get(m.name) !== m.awaySince).map((m) => MachineBanner({
      kind: 'away', machine: m, word: away(), now: now(),
      asking: agents().filter((a) => a.machine === m.name && (a.status === 'waiting' || a.status === 'error')).length,
      onDismiss: offer ? () => { dismissed.set(m.name, m.awaySince); ctx.updateDeck(); } : null,
    }).el);
    for (const b of backs) {
      out.push(MachineBanner({ kind: 'back', machine: b, at: b.at, waited: b.waited, onDismiss: () => { backs = backs.filter((x) => x !== b); ctx.updateDeck(); } }).el);
    }
    return out;
  }

  // Turning the deck's pages: the numbers, ‹ ›, and ← → all come here; the
  // tiles slide in from the side you turned to.
  function goPage(p) {
    const cur = deckPage || 0;
    if (p === cur || p < (S.panel ? NEEDS : 0) || p >= Math.max(pageCount(agents()), 1) + 1) return;
    slide = p > cur ? 1 : -1;
    deckPage = p;
    if (S.panel) updatePanel(); else ctx.updateDeck();
  }

  // Nothing on the deck yet: start one in a project, or add a session.
  function drawEmptyDeck() {
    const free = DeckGrid({ cls: 'grid4 small' });
    free.update({ agents: [], page: 0, tile: tileFor, drop: wireDrop, label: false });
    const projects = S.projects?.projects || [];
    const live = (S.live?.sessions || []).filter((s) => !s.onBoard);
    const start = sec('Start an agent', 'in a project', ['Projects', '#agents/projects'],
      projects.length ? h('div', { class: 'qlist' }, projects.slice(0, 4).map((p) => rrow(ctx.projectFace(p), p.tool ? TOOL_NAMES[p.tool] : 'Claude Code', p.name, `#start/0/${encodeURIComponent(p.name)}`)))
        : h('p', { class: 'txt' }, 'Projects are the folders your agents work in. Add one, then start agents in it from here.'),
      h('div', { class: 'actions' }, projects.length ? link(`Start in ${projects[0].name}`, `#start/0/${encodeURIComponent(projects[0].name)}`, 'p') : null, link('Add a project', '#agents/projects', projects.length ? '' : 'p')));
    const add = live.length ? sec('Or add a Claude session', `${live.length} running elsewhere`, null, blk(...live.map((s) => row(s.title || s.folder || 'Claude session', `${s.background ? 'in the background' : 'in a terminal'} · ${ago(s.started)}`, [
      btn('Add', (e) => ctx.busy(e.currentTarget, async () => { await commands.liveAdd(s.sessionId); await ctx.loadAll('state', 'live'); ctx.redraw(); }, 'Added to the deck'), '', { 'aria-label': `Add ${s.title || s.folder || 'this session'} to the deck` }),
    ], { name: true })))) : null;
    deck = null;
    return [h('header', { class: 'hd row2 lead-row' }, critter({ pose: 'idle', hat: { shape: 'propeller', color: 'blue' }, body: DIM, cut: GROUND, centre: true }),
      h('div', { class: 'hd' }, h('span', { class: 'eyebrow acc' }, 'Home'), h('h1', {}, 'Nothing on the deck ', h('em', {}, 'yet.')))),
    h('div', { class: 'deckrow' }, h('div', { class: 'deckmain narrow' }, free.el), h('div', { class: 'deckside wide' }, start, add))];
  }

  // ---- Panel view ----
  // The page as the wall panel draws it, and the "Needs you" screen one step
  // left of the first page, as on the wall panel and in the menu bar app.

  let panel = null; // { layout, grid, head, bars }

  const panelCells = (page) => (page !== NEEDS ? { agents: agents(), page, tile: tileFor, drop: wireDrop } : { spots: needsYouSpots(agents()).spots, tile: tileFor });
  const panelBars = () => ({ pages: pageCount(agents()), current: deckPage || 0, needsYou: needsYouSpots(agents()).count, hot: hotPage, onPage: goPage });

  // panelMachines: Panel view's header letters, in a workspace of more than one machine.
  const panelMachines = () => ({ machines: multi() ? machineList(S.machines) : [], away: away() });

  function drawPanel() {
    deck = null;
    const grid = DeckGrid({ cls: 'grid4 pgrid' });
    grid.update(panelCells(deckPage || 0));
    requestAnimationFrame(fitPanel);
    const leave = () => { S.panel = false; deckPage = Math.max(0, deckPage || 0); ctx.dropPanelAddress(); ctx.redraw(); };
    const head = PanelHead({ face: critter({ pose: 'hi', body: ORANGE, cut: BLACK }), agents: agents(), needsYou: (deckPage || 0) === NEEDS, ...panelMachines() });
    const bars = PageBars({ cls: 'pager pvpager' });
    bars.update(panelBars());
    const layout = PanelLayout({
      view: seg('View', [{ value: 'grid', text: 'Grid' }, { value: 'panel', text: 'Panel' }], 'panel', (v) => { if (v === 'grid') { leave(); document.activeElement?.blur(); } }, { key: 'pview' }),
      onLeave: leave, head: head.el, grid: grid.el, bars: bars.el,
    });
    panel = { layout, grid, head, bars };
    return layout.el;
  }

  function updatePanel() {
    ctx.syncBar();
    if (!panel || !panel.grid.el.isConnected) return ctx.redraw();
    panel.grid.update({ ...panelCells(deckPage || 0), slide });
    slide = 0;
    panel.head.update({ agents: agents(), needsYou: (deckPage || 0) === NEEDS, ...panelMachines() });
    panel.bars.update(panelBars());
    fitPanel();
    return undefined;
  }

  // fitPanel sizes Panel view's screen for the window (templates/PanelLayout.js).
  function fitPanel() {
    if (panel && panel.layout.el.isConnected) panel.layout.fit(ctx.viewport());
  }

  // fitDeck narrows the deck (never widens it) so it keeps clear of the
  // sidebar: the tiles get narrower and pets switch to their smaller whole-
  // pixel size, never a fractional scale (that blurs the pixels). petView():
  // the sidebar shows the pet, which covers the deck: it keeps its size for
  // the way back.
  function fitDeck(open, petView) {
    const m = deck?.grid.el.isConnected ? deck.grid.el.parentElement : null;
    if (!m) return;
    const pet = petView();
    if (open && pet) return;
    let max = '';
    const { width } = ctx.viewport();
    if (open && width > 900) {
      // The sidebar's width as it will be, not as it is mid-slide: reading
      // offsetWidth while the pet view shrinks back gave the old, wide one.
      const w = Math.min(parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--bar')) || 480, width);
      const room = width - w - m.getBoundingClientRect().left - 24;
      max = `${Math.max(280, Math.floor(room))}px`;
    }
    m.style.maxWidth = max;
  }

  // key: Home's keys. Esc leaves Panel view; ← → turn the deck's pages (not
  // in a switch, not By project). True when the key was Home's.
  function key(e, typing) {
    if (S.page !== 'home') return false;
    if (e.key === 'Escape') {
      if (!S.panel) return false;
      S.panel = false;
      ctx.redraw();
      return true;
    }
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return false;
    const inSwitch = document.activeElement?.getAttribute('role') === 'radio' && !document.activeElement.closest('.pager, .pvbar');
    if (typing || inSwitch || byProject()) return false;
    e.preventDefault();
    const next = (deckPage || 0) + (e.key === 'ArrowRight' ? 1 : -1);
    if (next >= (S.panel ? NEEDS : 0) && next < pageCount(agents())) goPage(next);
    return true;
  }

  return {
    route: { body: 'home-body', draw: drawHome, needs: ['update', 'devices', 'ports', 'state'], extras: ['projects', 'live', 'telegram', 'machines', 'settings'], top: false },
    update,
    updatePanel,
    // shown: the deck or Panel view is on screen (a tile then only opens the sidebar).
    shown: () => !!(deck?.grid.el.isConnected || (S.panel && panel?.grid.el.isConnected)),
    deckShown: () => !!deck?.grid.el.isConnected,
    order,
    key,
    fitDeck,
    fitPanel,
    machinesChanged,
  };
}
