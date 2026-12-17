// agents deck Settings. Every control calls the service's management API
// (/admin/v1, docs/protocol.md): the same calls the CLI makes. Plain DOM, no
// innerHTML: names and messages from the service are always text.

import { setSkew, now, rel } from './rules/clock.js';
import { say, pct } from './rules/formats.js';
import { boardOf, devBoard } from './rules/boards.js';
import { appUpdate } from './rules/updates.js';
import { poseOf } from './rules/look.js';
import { AgentMap, dim, dimDrawing } from './map.js';
import { heartSVG } from './art/hearts.js';
import { petKind, levelAt, STAGES, STAGE_NAMES, STAGE_LEVEL, MOOD_NAMES, MAX_HEARTS } from './rules/levels.js';
import { h, sv, put, svgNode, swap } from './atoms/dom.js';
import { icon, ico, dot } from './atoms/icon.js';
import { setSprite, petNode, setPet as drawPet, critter, projectFace } from './atoms/sprite.js';
import { Button } from './atoms/Button.js';
import { Chip } from './atoms/Chip.js';
import { Switch } from './atoms/Switch.js';
import { PageHead } from './atoms/PageHead.js';
import { BoardScreen, thumb } from './atoms/BoardScreen.js';
import { Note } from './atoms/Note.js';
import { Select } from './atoms/Select.js';
import { tgDat, tgActs } from './atoms/tgParts.js';
import { LimitRow } from './molecules/LimitRow.js';
import { ChoiceGroup, radioKeys } from './molecules/ChoiceGroup.js';
import { SettingRow } from './molecules/SettingRow.js';
import { Section } from './molecules/Section.js';
import { Block } from './molecules/Block.js';
import { JobProgress } from './molecules/JobProgress.js';
import { WifiForm } from './molecules/WifiForm.js';
import { ErrorBox } from './molecules/ErrorBox.js';
import { MenuButton } from './molecules/MenuButton.js';
import { TOOL_NAMES, agentName, askOf, asksYou, hungry, onNeedsYouScreen } from './rules/agent.js';
import { acctColor } from './atoms/swatch.js';
import { plural, cap, ctxPct, tileMeta } from './rules/words.js';
import { ago, whenText, hhmm, whenAt, whenShort } from './rules/time.js';
import { SCOPES, scopeWords, scopeLower } from './rules/scopes.js';
import { VIA, VIA_ICON, linkStates } from './rules/links.js';
import {
  tgBridgesOf, tgAgentIn, tgNameIn, tgNameCapIn, tgEndedIn, tgOpenIn, tgBot, tgUser, tgChatName, tgKind, tgChatKey, tgTries, tgWho,
} from './rules/telegram.js';
import { AgentDetails } from './organisms/AgentDetails.js';
import { KitPage } from './pages/KitPage.js';
import { GeneralPage } from './pages/GeneralPage.js';
import { UpdatesPage } from './pages/UpdatesPage.js';
import { TroubleshootPage } from './pages/TroubleshootPage.js';
import { AboutPage } from './pages/AboutPage.js';
import { AgentsPage } from './pages/AgentsPage.js';
import { StartPage } from './pages/StartPage.js';
import { TelegramPage } from './pages/TelegramPage.js';
import { NetworkPage } from './pages/NetworkPage.js';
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
  rates: {}, // job id -> {t, done} for time left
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

// mb: megabytes with one decimal; anything started shows as at least 0.1.
const mb = (n) => (n > 0 && n < 104858 ? '0.1' : (n / 1048576).toFixed(1));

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
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
// chip: a status in a square; ic is an icon's name, or 'dot' for a square dot.
const chip = (text, cls = '', ic = null, attrs = {}) => Chip({ text, cls, icon: ic, attrs }).el;
const toggle = (label, on, onChange, opts = {}) => Switch({ label, on, onChange, ...opts }).el;
// seg: a group of choices, one picked (a radio group: arrow keys move).
const seg = (label, options, current, onChange, opts = {}) => ChoiceGroup({ label, options, current, onChange, ...opts }).el;
// head: the page's eyebrow and headline (the headline may end in an
// orange italic word).
const head = (eyebrow, title, em) => PageHead({ eyebrow, title, em }).el;
// sec: a section with its rule (name, meta on the right, a link) and content.
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
// row: a line in a block (molecules/SettingRow.js).
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;

// labelled: a setting's line in a board's page: a label on the left.
function labelled(label, content, right, opts = {}) {
  return h('div', { class: 'row top', 'data-row': opts.id },
    h('span', { class: 'lbl' }, label),
    h('div', { class: 'grow' }, content),
    right && [right].flat().filter(Boolean).length ? h('div', { class: 'r' }, right) : null,
    opts.extra ? [opts.extra].flat().filter(Boolean).map((e) => (e.classList ? (e.classList.add('full'), e) : e)) : null);
}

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


// connChip: how a device is connected, one fixed size.
function connChip(d) {
  if (d.state === 'revoked') return chip('Cut off', 'off st');
  if (d.state === 'waiting') return chip('Waiting', 'fill st');
  if (d.job) {
    const j = S.jobs[d.job];
    return chip(j ? `Updating ${j.percent}%` : 'Updating', 'acc st');
  }
  if (!d.online) return chip('Offline', 'off st', 'offline');
  return chip(VIA[d.connection] || 'Connected', 'ok st', VIA_ICON[d.connection]);
}

const hasUpdate = (d) => d.status && (d.status.state === 'update' || d.status.state === 'local') && d.status.ready;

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
const boardsWaiting = (sys) => (sys?.boards?.pending || 0) + (sys?.ports?.new || 0);
const updatesReady = (sys) => (appUpdate(sys?.update) ? 1 : 0) + (sys?.firmware_updates || 0);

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

// ---- Home: the deck ------------------------------------------------------------------------
// Home is the deck: the agents as tiles in pages of 16 (the wall panel's
// 4 × 4), what needs you and what is ready for you. A tile opens the agent;
// a free spot starts one. The tiles follow the service's live state
// (/v1/events), drawn with the deck's own critters (art/critter.js).

const SPOTS = 16;
const TOOL_COLORS = { claude: '#C98B6B', codex: '#4FB3A6' };
// The colour in a tile's corner: its Claude account's, else its tool's.
const chipColor = (a) => (a.account ? acctColor(a.account) : TOOL_COLORS[a.tool] || '#E8E4DC');

// setFace draws an agent where a small face of it goes (the Needs you list,
// the mini deck, the CPU list): its pet while it has one, else its critter.
// Pets everywhere: never a critter for an agent with a pet.
// setPet: the pet atom, with the burst of an egg you are watching hatch.
const hatchFx = (a) => ({ hatching: Date.now() < (hatching.get(a.id) || 0), born: Date.now() < (bornUntil.get(a.id) || 0) });
const setPet = (el, a, more = {}) => drawPet(el, a, { ...hatchFx(a), ...more });
function setFace(el, a, pose) {
  if (a?.pet) {
    setPet(el, a, { pose, bubble: false });
    el.style.setProperty('--pb', petFloor(el));
  } else setSprite(el, pose, a?.tool || 'claude', a?.hat || null, { bubble: false });
}
// petFloor: the lowest row the pet's art reaches, in pet pixels (13 for a
// grown-up, 14 for a baby, 15 for a cracked egg), so a face can stand every
// pet on the same floor. Measured once per drawing.
const petFloors = new Map();
function petFloor(el) {
  const k = el.dataset.pose;
  if (!petFloors.has(k)) {
    let b = 13;
    for (const p of el.querySelectorAll('path'))
      for (const m of (p.getAttribute('d') || '').matchAll(/M(-?[\d.]+) (-?[\d.]+)h(-?[\d.]+)v(-?[\d.]+)/g)) b = Math.max(b, +m[2] + +m[4]);
    petFloors.set(k, b);
  }
  return petFloors.get(k);
}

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

const bySlot = () => [...agentsList()].sort((x, y) => (x.slot ?? 999) - (y.slot ?? 999));
const pageCount = () => {
  const list = agentsList();
  const last = list.length ? Math.max(...list.map((a) => a.slot ?? 0)) : 0;
  return Math.floor(last / SPOTS) + 1;
};
function tileClass(a) {
  if (a.status === 'waiting') return 'wait';
  if (a.status === 'error') return 'err';
  if (hungry(a)) return 'hungry';
  if (['idle', 'starting', 'exited'].includes(a.status)) return 'idle';
  return 'run';
}

// A tile, kept per agent and updated in place, so its critter keeps moving.
const tileEls = new Map();
// tileFor: Home's tile for a. It takes the agent only, so it is safe as a
// callback (agents.map(tileFor)): map passes an index and the array too.
const tileFor = (a) => tileIn(a, tileEls, true);
// tileIn: a's tile in cache, Home's or the map's (one element sits in one
// place); deckDrag: Home's drag to reorder.
function tileIn(a, cache, deckDrag) {
  let t = cache.get(a.id);
  if (!t) {
    const ring = h('i', { class: 'ring', 'aria-hidden': 'true' });
    const ch = h('i', { class: 'ch', 'aria-hidden': 'true' });
    const spr = h('span', { class: 'spr c dk', 'aria-hidden': 'true' });
    const tn = h('span', { class: 'tn' });
    const tm = h('span', { class: 'tm' });
    const qb = h('span', { class: 'qb', hidden: true });
    const el = h('a', { class: 'tile', href: `#home/${encodeURIComponent(a.id)}`, draggable: 'true', 'data-id': a.id }, ring, ch, qb, spr, tn, tm);
    if (deckDrag) wireDrag(el, a.id);
    t = { el, ring, ch, qb, spr, tn, tm, sig: '' };
    cache.set(a.id, t);
  }
  const cls = tileClass(a);
  const ready = !!a.pet?.ready && cls !== 'wait' && cls !== 'err';
  const out = outUntil(a) && cls !== 'wait' ? outUntil(a) : '';
  const meta = ready ? 'ready to hatch' : out ? `out · ${whenText(out)}` : tileMeta(a, now());
  const pct = a.status === 'running' && !out ? ctxPct(a) : 0;
  const queued = a.queued || 0;
  const sig = `${cls}|${agentName(a)}|${meta}|${pct}|${chipColor(a)}|${queued}|${a.id === S.arg ? 'cur' : ''}|${out}`;
  if (t.sig !== sig) {
    t.sig = sig;
    const cur = a.id === S.arg && S.page === 'home';
    t.el.className = `tile ${cls}${ready ? ' hatchy' : ''}${out ? ' uout' : ''}${cur ? ' cur' : ''}`;
    t.el.setAttribute('href', cur ? '#home' : `#home/${encodeURIComponent(a.id)}`);
    if (cur) t.el.setAttribute('aria-current', 'true'); else t.el.removeAttribute('aria-current');
    t.tn.textContent = agentName(a);
    t.tm.textContent = meta;
    t.ring.hidden = !pct;
    t.ring.style.setProperty('--p', `${pct}%`);
    t.ch.style.background = cls === 'wait' ? '#0A0A0A' : chipColor(a);
    // Prompts waiting for its turn to end: "+2" in the corner.
    t.qb.hidden = !queued;
    t.qb.textContent = `+${queued}`;
    t.qb.title = queued ? `${plural(queued, 'prompt')} queued: ${queued === 1 ? 'it goes' : 'they go'} in when this turn ends` : '';
    t.el.setAttribute('aria-label', `${agentName(a)}, ${a.status === 'waiting' ? 'needs you' : meta}${queued ? `, ${queued} queued` : ''}`);
  }
  if (a.pet) {
    // Woken from hibernation (it ate): the ice cracks off, once.
    if (t.mood === 'asleep' && a.pet.mood !== 'asleep') t.wakeUntil = Date.now() + 2000;
    t.mood = a.pet.mood;
    setPet(t.spr, a, { waking: Date.now() < (t.wakeUntil || 0) });
  } else {
    t.spr.className = 'spr c dk';
    setSprite(t.spr, poseOf(a), a.tool, a.hat);
  }
  return t.el;
}

// A free spot: it starts an agent there. The first one on a page says so.
function freeSpot(slot, label) {
  const el = h('a', { class: 'tile free', href: `#start/${slot}`, 'aria-label': `A free spot: start an agent in spot ${slot % SPOTS + 1} of page ${Math.floor(slot / SPOTS) + 1}` },
    label ? h('span', { class: 'fs' }, icon('plus', 20, 1.8), h('span', { class: 'tm' }, 'Start an agent')) : null);
  wireDrop(el, slot);
  return el;
}

// Drag a tile onto another (they swap) or onto a free spot: the service
// keeps the order, so the boards follow. By project, a tile swaps only with
// another in its project (there are no free spots there).
let dragId = null;
const canDrop = (id) => {
  if (!dragId || dragId === id) return false;
  if (!byProject()) return true;
  const of = (x) => agentsList().find((a) => a.id === x);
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
    const target = slot ?? agentsList().find((a) => a.id === id)?.slot;
    if (!canDrop(id) || target == null) return;
    try { await commands.agentMove(dragId, target); } catch (ex) { if (ex.status !== 401) toast(ex.message, true); }
    await load('state');
    updateDeck();
  });
}

// cells: the page's 16 spots, tiles and free ones, in order.
function cells(page) {
  const at = new Map(agentsList().map((a) => [a.slot, a]));
  const out = [];
  let labelled = false;
  for (let i = 0; i < SPOTS; i++) {
    const slot = page * SPOTS + i;
    const a = at.get(slot);
    if (a) out.push(tileFor(a));
    else { out.push(freeSpot(slot, !labelled)); labelled = true; }
  }
  return out;
}

// reconcile puts want into parent in order, moving only what moved.
function reconcile(parent, want) {
  want.forEach((el, i) => { if (parent.children[i] !== el) parent.insertBefore(el, parent.children[i] || null); });
  while (parent.children.length > want.length) parent.lastChild.remove();
}

// ---- Home by project ------------------------------------------------------------------------------
// Home shows the tiles as the deck has them (All: pages of 16, the default)
// or under their project (By project: a header per project, No project last,
// and a chip per project to show only that one). This browser remembers both.

const HOME_PREF = 'settings.home';
let homePref = { view: 'all', filter: 'all' };
try {
  const v = JSON.parse(localStorage.getItem(HOME_PREF) || 'null');
  if (v && ['all', 'project'].includes(v.view)) homePref = { view: v.view, filter: typeof v.filter === 'string' ? v.filter : 'all' };
} catch (e) { /* private window */ }
function setHomePref(patch) {
  homePref = { ...homePref, ...patch };
  try { localStorage.setItem(HOME_PREF, JSON.stringify(homePref)); } catch (e) { /* private window */ }
}
// byProject: Home's grid is grouped now (the panel view and the agent
// page's small deck keep their pages).
const byProject = () => homePref.view === 'project' && S.page === 'home' && !S.panel && hasProjects();
const NO_PROJECT = 'none';
const groupKey = (a) => a.project?.id || NO_PROJECT;
const lastSegment = (p) => p.replace(/[/\\]+$/, '').split(/[/\\]/).pop() || p;
// The switch shows once there are projects, or agents in one.
const hasProjects = () => (S.projects?.projects || []).length > 0 || agentsList().some((a) => a.project);

// projectGroups: the agents by project, in the Projects list's order (any it
// doesn't list yet by name), No project last; each in the deck's order.
function projectGroups() {
  const list = S.projects?.projects || [];
  const order = new Map(list.map((p, i) => [p.id, i]));
  const groups = new Map();
  for (const a of bySlot()) {
    const k = groupKey(a);
    if (!groups.has(k)) groups.set(k, { key: k, name: a.project?.name || 'No project', agents: [], project: list.find((p) => p.id === k) });
    groups.get(k).agents.push(a);
  }
  const rank = (g) => (g.key === NO_PROJECT ? 2e6 : order.get(g.key) ?? 1e6);
  return [...groups.values()].sort((x, y) => rank(x) - rank(y) || x.name.localeCompare(y.name));
}

// groupFolders: which of the project's folders its agents are in, with
// counts, in the project's own order: [{path, n}]. Only when it has more
// than one folder, or its agents are in more than one.
function groupFolders(g) {
  const n = new Map();
  for (const a of g.agents) if (a.projectFolder) n.set(a.projectFolder, (n.get(a.projectFolder) || 0) + 1);
  const known = g.project?.paths || g.project?.folders || [];
  if (known.length < 2 && n.size < 2) return [];
  const at = (p) => { const i = known.indexOf(p); return i < 0 ? known.length : i; };
  return [...n].map(([path, c]) => ({ path, n: c })).sort((x, y) => at(x.path) - at(y.path) || y.n - x.n || x.path.localeCompare(y.path));
}

// The shown filter: a group that is gone shows them all.
const homeFilter = (groups) => (groups.some((g) => g.key === homePref.filter) ? homePref.filter : 'all');

// homeBar: over the tiles: All or By project, and in By project a chip per
// project (and No project) with its count.
function homeBar() {
  if (!hasProjects()) return null;
  const view = seg('Show', [{ value: 'all', text: 'All' }, { value: 'project', text: 'By project' }], homePref.view,
    (v) => { setHomePref({ view: v }); updateDeck(); deck?.bar.querySelector('[aria-checked="true"]')?.focus(); }, { key: 'home-view' });
  if (homePref.view !== 'project') return [view];
  const groups = projectGroups();
  const cur = homeFilter(groups);
  const chipBtn = (key, text, n) => h('button', {
    type: 'button', class: `chip fchip${cur === key ? ' fill' : ''}`, 'aria-pressed': cur === key ? 'true' : 'false', 'data-k': `home-filter:${key}`,
    onclick: () => { setHomePref({ filter: key }); updateDeck(); },
  }, `${text} ${n}`);
  return [view, h('div', { class: 'chips', role: 'group', 'aria-label': 'Show the agents of' },
    chipBtn('all', 'All', agentsList().length), ...groups.map((g) => chipBtn(g.key, g.name, g.agents.length)))];
}

// fillGroups: a section per project (or only the chosen one), kept per
// project so the tiles in it move only when they have to.
const groupEls = new Map();
function fillGroups() {
  const groups = projectGroups();
  const cur = homeFilter(groups);
  const els = groups.filter((g) => cur === 'all' || g.key === cur).map((g) => {
    let el = groupEls.get(g.key);
    if (!el) {
      el = { head: h('div', { class: 'rule' }), folders: h('p', { class: 'sub pgf' }), grid: h('div', { class: 'grid4' }) };
      el.sec = h('section', { class: 'pgroup', 'data-group': g.key }, el.head, el.folders, el.grid);
      groupEls.set(g.key, el);
    }
    el.head.replaceChildren(h('h2', {}, g.name), h('span', { class: 'm' }, plural(g.agents.length, 'agent')));
    const fs = groupFolders(g);
    el.folders.hidden = !fs.length;
    put(el.folders, ...fs.flatMap((f, i) => [i ? ' · ' : null, h('span', { title: f.path }, `${lastSegment(f.path)} ${f.n}`)]));
    el.grid.setAttribute('aria-label', `Agents in ${g.name}`);
    reconcile(el.grid, g.agents.map(tileFor));
    return el.sec;
  });
  reconcile(deck.groups, els);
}

// Home's order of agents, for stepping through them with ← →.
const homeOrder = () => (byProject() ? projectGroups().flatMap((g) => g.agents) : bySlot());

// qrow: an agent that needs you, in the deck's side column.
function qrow(a) {
  const face = h('span', { class: 'face dk' });
  face.style.setProperty('--body', '#FF4D00');
  face.style.setProperty('--cut', '#0A0A0A');
  const spr = h('span', { class: 'spr c' });
  setFace(spr, a, 'wait');
  face.append(spr);
  return h('a', { class: 'qrow', href: `#${S.page === 'home' ? 'home' : 'agent'}/${encodeURIComponent(a.id)}` }, face,
    h('span', { class: 'grow' }, h('span', { class: 'eyebrow', title: agentName(a) }, agentName(a)), h('span', { class: 'mono q' }, askOf(a).q)));
}

// rrow: something ready for you, in the deck's side column.
function rrow(vis, eyebrow, title, href, onclick) {
  return h('a', { class: 'rrow', href, onclick }, h('span', { class: 'vis' }, vis), h('span', { class: 'grow' }, h('span', { class: 'eyebrow acc2' }, eyebrow), h('span', { class: 'nm' }, title)));
}

function readyRows() {
  const sys = S.system || {};
  const u = S.update || {};
  const rows = [];
  if (appUpdate(u) && S.laterUpdate !== u.version) rows.push(rrow(h('span', { class: 'mono p vv' }, u.version), u.state === 'ready' ? 'Update' : 'Update out', `agents deck ${u.version}`, '#updates'));
  for (const d of (S.devices?.devices || []).filter((x) => x.state === 'waiting')) rows.push(rrow(devScreen(d, 'xs'), 'Wants to join', d.name, `#board/${encodeURIComponent(d.id)}`));
  for (const p of (S.ports?.ports || []).filter((x) => x.state === 'new')) rows.push(rrow(icon('usb', 18, 1.8), 'New USB port', p.likely === 'esp32-usb' || p.likelyName ? 'ESP32 board' : p.id, `#new-board/${encodeURIComponent(p.id)}`));
  if (sys.firmware_updates) rows.push(rrow(icon('board', 18, 1.8), 'Board firmware', sys.firmware_updates === 1 ? 'One board can update' : `${say(sys.firmware_updates)} boards can update`, '#updates'));
  // An egg ready to hatch: opening its agent hatches it.
  for (const a of agentsList().filter((x) => x.pet?.ready)) {
    const egg = h('span', { class: 'spr pet' });
    egg.append(petNode(a.pet, { hat: a.hat, still: true }).node);
    rows.push(rrow(egg, 'An egg is ready', `${agentName(a)}: open it to see it hatch`, `#home/${encodeURIComponent(a.id)}`));
  }
  rows.push(...tgHeldCards());
  return rows;
}

// ---- Usage limits -----------------------------------------------------------------------------
// How much of each account's usage is gone, as Claude Code and Codex report
// it themselves (state.limits; docs/protocol.md, "Usage limits"): the week,
// a model's week once it is hit, Codex's buckets. Direct use only, and only
// as fresh as the last agent that ran in that account.

const limitsList = () => (S.state?.limits || []).filter((l) => (l.windows || []).some((w) => !w.hidden));
// outUntil: when an agent whose account (or model) is out can run again.
const outUntil = (a) => (a.outUntil && new Date(a.outUntil) > Date.now() ? a.outUntil : '');
// limitsOf: the limits of an agent's account in its tool.
const limitsOf = (a) => limitsList().find((l) => l.tool === a.tool && (l.account || '') === (a.account?.name || ''));
function limitColor(l) {
  if (l.tool !== 'claude' || !l.account) return TOOL_COLORS[l.tool] || '#E8E4DC';
  const acc = (S.accounts || []).find((x) => x.name === l.account) || agentsList().find((a) => a.account?.name === l.account)?.account;
  return acc ? acctColor(acc) : TOOL_COLORS.claude;
}
const staleLimits = (l) => Date.now() - new Date(l.asOf).getTime() > 30 * 60000;
function limitHead(l) {
  const sq = h('span', { class: 'sq', 'aria-hidden': 'true' });
  sq.style.background = limitColor(l);
  const name = l.tool === 'codex' ? 'Codex' : `${l.account ? `${l.account} · ` : ''}Claude`;
  return h('div', { class: 'uh' }, sq, h('span', { class: 'nm' }, name), h('span', { class: 'm' }, staleLimits(l) ? `as of ${ago(l.asOf)}` : (l.plan || '')));
}
// usageSec: every account's limits, in the deck's side column.
function usageSec() {
  const ls = limitsList();
  if (!ls.length) return null;
  const hot = ls.filter((l) => l.level !== 'ok').length;
  return h('section', { class: 'sec usage', id: 'usage' },
    h('div', { class: 'rule' }, h('h2', {}, 'Usage'), h('span', { class: `m${hot ? ' hot' : ''}` }, hot ? `${say(hot).toLowerCase()} running low` : 'plenty left')),
    ls.map((l) => h('div', { class: `uacct ${l.level}` }, limitHead(l), (l.windows || []).filter((w) => !w.hidden).map((w) => LimitRow({ limits: l, window: w }).el))),
    h('p', { class: 'unote' }, 'As Claude Code and Codex report it, for direct use only. It moves while an agent in that account works.'));
}

function summaryStrip() {
  const sys = S.system || {};
  const need = agentsList().filter(asksYou).length;
  const u = S.update || {};
  const nUpd = (appUpdate(u) && S.laterUpdate !== u.version ? 1 : 0) + (sys.firmware_updates || 0);
  const nBoards = boardsWaiting(sys);
  const jump = (id) => (e) => { e.preventDefault(); document.getElementById(id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }); };
  const c = cpuOf();
  return h('nav', { class: `strip${c ? ' cpu' : ''}`, 'aria-label': 'Summary' },
    c ? h('a', { href: '#agents/cpu', class: c.busy ? 'hotc' : '' }, h('span', { class: 'n' }, pct(c.percent)), h('span', { class: 'l' }, 'CPU', h('br'), cpuSecond(c))) : null,
    h('a', { href: need ? `#home/${encodeURIComponent(agentsList().find(asksYou).id)}` : '#home', class: need ? 'hotc' : '' }, h('span', { class: 'n' }, String(need)), h('span', { class: 'l' }, need === 1 ? 'agent' : 'agents', h('br'), need === 1 ? 'needs you' : 'need you')),
    h('a', { href: '#updates', onclick: nUpd && S.page === 'home' ? jump('ready') : null }, h('span', { class: 'n' }, String(nUpd)), h('span', { class: 'l' }, nUpd === 1 ? 'update' : 'updates', h('br'), 'ready')),
    h('a', { href: '#boards' }, h('span', { class: 'n' }, String(nBoards)), h('span', { class: 'l' }, nBoards === 1 ? 'board' : 'boards', h('br'), 'waiting')),
    h('a', { class: 'st', href: '#troubleshoot' },
      h('span', {}, h('span', { class: 'p' }, '$'), ' ', h('span', { class: 'w' }, 'agentctl status')),
      h('span', {}, connOK ? h('span', { class: 'okc' }, 'running') : h('span', { class: 'badc' }, 'not answering'), ` ${sys.version || ''}`)));
}

// The deck's refs while Home is open; updateDeck fills them from the state.
let deck = null;

function drawHome() {
  if (S.panel) return drawPanel();
  const list = agentsList();
  if (!list.length && S.state) return drawEmptyDeck();
  const grid = h('div', { class: 'grid4', 'aria-label': 'Agents' });
  const groups = h('div', { class: 'pgroups' });
  const bar = h('div', { class: 'homebar' });
  const pager = h('div', { class: 'pager' });
  const side = h('div', { class: 'deckside' });
  deck = { grid, groups, bar, pager, side, strip: h('div', { class: 'stripwrap' }) };
  fillDeck();
  return [h('h1', { class: 'sr' }, 'Home'), deck.strip, h('div', { class: 'deckrow' }, h('div', { class: 'deckmain' }, bar, grid, groups, pager), side)];
}

function updateDeck() {
  syncBar();
  if (S.page === 'agent') return updateAgent();
  if (S.page !== 'home' || !deck || !deck.grid.isConnected) { if (S.page === 'home') draw(true); return; }
  if (!agentsList().length) { draw(true); return; }
  fillDeck();
}

function fillDeck() {
  const pages = pageCount();
  S.deckPage = Math.max(0, Math.min(S.deckPage || 0, pages - 1)); // the Needs you screen is Panel view's
  const grouped = byProject();
  const bar = homeBar();
  deck.bar.hidden = !bar;
  if (bar) put(deck.bar, ...bar);
  deck.grid.hidden = grouped;
  deck.groups.hidden = !grouped;
  const viewSeg = seg('View', [{ value: 'grid', text: 'Grid' }, { value: 'panel', text: 'Panel' }], 'grid', (v) => { if (v === 'panel') { S.panel = true; draw(true); document.activeElement?.blur(); } }, { key: 'view' });
  if (grouped) {
    reconcile(deck.grid, []);
    fillGroups();
    const n = deck.groups.querySelectorAll('.tile').length;
    deck.pager.replaceChildren(h('span', { class: 'sub' }, `${plural(n, 'agent')}${n < agentsList().length ? ` of ${agentsList().length}` : ''}`), h('span', { class: 'sp' }), viewSeg);
  } else {
    reconcile(deck.groups, []);
    reconcile(deck.grid, cells(S.deckPage));
    slideIn(deck.grid);
    const onPage = agentsList().filter((a) => Math.floor((a.slot ?? 0) / SPOTS) === S.deckPage).length;
    const pageBtns = [];
    for (let p = 0; p < pages + (onPage === SPOTS && S.deckPage === pages - 1 ? 1 : 0); p++) {
      const hot = agentsList().some((a) => asksYou(a) && Math.floor((a.slot ?? 0) / SPOTS) === p);
      pageBtns.push(h('button', { type: 'button', class: `pg${hot ? ' hot' : ''}`, 'aria-current': p === S.deckPage ? 'page' : null, 'aria-label': `Page ${p + 1}${hot ? ', an agent there needs you' : ''}`,
        onclick: () => goPage(p) }, String(p + 1)));
    }
    deck.pager.replaceChildren(h('span', { class: 'kl' }, 'Page'), ...pageArrows(pageBtns, pageBtns.length),
      h('span', { class: 'sub' }, `${plural(onPage, 'agent')}${onPage < SPOTS ? ` · ${SPOTS - onPage} free` : ''}`), h('span', { class: 'sp' }), viewSeg);
  }
  const lost = agentsList().filter((a) => a.lost);
  put(deck.strip, summaryStrip(), cpuBlock(), lost.length ? h('div', { class: 'blk lostbar' }, h('div', { class: 'row thin' },
    h('span', { class: 'txt grow' }, `${lost.length === 1 ? 'One agent was' : `${say(lost.length)} agents were`} lost with tmux. Restore brings ${lost.length === 1 ? 'it' : 'them'} back where ${lost.length === 1 ? 'it' : 'they'} stopped.`),
    btn('Restore all', (e) => busy(e.currentTarget, async () => { await commands.restoreAll(); await load('state'); updateDeck(); }, 'Restoring'), 'p', { 'data-k': 'restore-all' }))) : null);
  const need = agentsList().filter(asksYou);
  const tgn = tgNeeds();
  const ready = readyRows();
  const needsSec = h('section', { class: 'sec', id: 'needs' }, h('div', { class: 'rule' }, h('h2', {}, 'Needs you')),
    need.length || tgn.length ? h('div', { class: 'qlist' }, tgn.map(tgNeedCard), need.map(qrow)) : h('p', { class: 'sub' }, 'When an agent asks for a yes or a pick, it shows up here.'));
  const count = need.length + tgn.length;
  const readySec = h('section', { class: 'sec', id: 'ready' }, h('div', { class: 'rule' }, h('h2', {}, 'Ready for you'), h('span', { class: 'm' }, ready.length ? String(ready.length) : 'all up to date')),
    ready.length ? h('div', { class: 'qlist' }, ready) : null);
  const title = count ? h('p', { class: 'serif big' }, `${say(count)} need`, count === 1 ? 's ' : ' ', h('em', {}, 'you.'))
    : h('p', { class: 'serif big' }, 'Nothing needs ', h('em', {}, 'you.'));
  put(deck.side, title, needsSec, readySec, usageSec());
}

// Turning the deck's pages: the numbers, ‹ ›, and ← → all come here; the
// tiles slide in from the side you turned to.
function goPage(p) {
  const cur = S.deckPage || 0;
  if (p === cur || p < (S.panel ? NEEDS : 0) || p >= Math.max(pageCount(), 1) + 1) return;
  S.slide = p > cur ? 1 : -1;
  S.deckPage = p;
  if (S.panel) updatePanel(); else updateDeck();
}
function slideIn(el) {
  if (!S.slide || !el) return;
  el.classList.remove('slide-next', 'slide-prev');
  void el.offsetWidth; // restart the animation
  el.classList.add(S.slide > 0 ? 'slide-next' : 'slide-prev');
  S.slide = 0;
}
function pageArrows(btns, count, min = 0) {
  const cur = S.deckPage || 0;
  const arr = (dir, label, glyph) => h('button', { type: 'button', class: 'pg arr', 'aria-label': label, disabled: cur + dir < min || cur + dir >= count, onclick: () => goPage(cur + dir) }, glyph);
  return [arr(-1, 'Previous page (←)', '‹'), ...btns, arr(1, 'Next page (→)', '›')];
}
// The "Needs you" screen, one step left of the first page in Panel view, as
// on the wall panel and in the menu bar app: the agents at work, asking or
// hungry, each in the spot the service gave it (attentionSlot), or in deck
// order from a service that gives none.
const NEEDS = -1;
function needsYouSpots() {
  const spots = Array(SPOTS).fill(null);
  let placed = 0;
  for (const a of agentsList()) {
    const s = a.attentionSlot || 0;
    if (s >= 1 && s <= SPOTS && !spots[s - 1]) { spots[s - 1] = a; placed++; }
  }
  const wanting = bySlot().filter(onNeedsYouScreen);
  if (!placed && wanting.length) {
    wanting.slice(0, SPOTS).forEach((a, i) => { spots[i] = a; });
    return { spots, count: wanting.length };
  }
  return { spots, count: placed + wanting.filter((a) => !a.attentionSlot).length };
}
function panelCells(page) {
  if (page !== NEEDS) return cells(page);
  return needsYouSpots().spots.map((a) => (a ? tileFor(a) : h('div', { class: 'tile free nyfree', 'aria-hidden': 'true' })));
}
function panelPager() {
  const pages = pageCount();
  const cur = S.deckPage || 0;
  const { count } = needsYouSpots();
  // its mark, at the left of the page buttons: how many are there, solid
  // orange while you are on it
  const btns = [h('button', { type: 'button', class: 'pg ny', 'aria-current': cur === NEEDS ? 'page' : null, 'aria-label': `Needs you: ${count} ${count === 1 ? 'agent' : 'agents'} (←)`,
    title: 'Needs you: the agents at work, asking you or hungry', onclick: () => goPage(NEEDS) }, cur === NEEDS ? '' : String(count))];
  for (let p = 0; p < pages; p++) {
    const hot = agentsList().some((a) => asksYou(a) && Math.floor((a.slot ?? 0) / SPOTS) === p);
    btns.push(h('button', { type: 'button', class: `pg${hot ? ' hot' : ''}`, 'aria-current': p === cur ? 'page' : null, 'aria-label': `Page ${p + 1}`, onclick: () => goPage(p) }, String(p + 1)));
  }
  return pageArrows(btns, pages, NEEDS);
}
// panelHead: the line over the panel's grid, as the panel draws it: how
// many agents, how many wait for you and how many run.
function panelHead() {
  const all = agentsList();
  const wait = all.filter(asksYou).length, run = all.filter((a) => a.status === 'running').length;
  return h('div', { class: 'pvhead mono' }, h('span', { class: 'pvface' }, critter({ pose: 'hi', body: '#FF4D00', cut: '#000' })), h('span', {}, `×${all.length}`),
    (S.deckPage || 0) === NEEDS ? h('span', { class: 'acc' }, ' · needs you') : null, h('span', { class: 'sp' }),
    wait ? h('span', { class: 'acc' }, `${wait} wait`) : null, wait && run ? ' · ' : null, run ? h('span', { class: 'acc' }, `${run} run`) : null);
}
function updatePanel() {
  syncBar();
  const g = $('.pgrid');
  if (!g) return draw(true);
  reconcile(g, panelCells(S.deckPage || 0));
  slideIn(g);
  $('.pvhead')?.replaceWith(panelHead());
  $('.pvpager')?.replaceChildren(...panelPager());
  fitPanel();
}

// fitPanel sizes Panel view's screen in whole pixels: 4 x 4 tiles of a
// whole, even width (so a pet centres on whole pixels), rows a little
// shorter than wide so the head line fits the square (as the wall panel
// does), even 6 px gaps; the screen lands on whole pixels, and so does
// every pet. Tiles never overlap or touch.
const PANEL = { max: 636, pad: 14, gap: 6, head: 26 };
function fitPanel() {
  const scr = $('.pvscreen'), g = $('.pgrid');
  if (!scr || !g) return;
  const barred = document.documentElement.classList.contains('barred');
  const bar = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--bar')) || 480;
  const side = window.innerWidth <= 900 ? 28 : barred ? bar + 60 : 380;
  const avail = Math.floor(Math.min(PANEL.max, window.innerHeight - 150, window.innerWidth - side));
  const inner = avail - 2 * PANEL.pad - 3 * PANEL.gap;
  const cell = Math.max(48, Math.floor(inner / 4) & ~1);
  const row = Math.max(48, Math.floor((inner - PANEL.head) / 4));
  scr.style.setProperty('--pc', `${cell}px`);
  scr.style.setProperty('--pr', `${row}px`);
  scr.style.width = `${4 * cell + 3 * PANEL.gap + 2 * PANEL.pad}px`;
  scr.style.height = `${PANEL.head + 4 * row + 3 * PANEL.gap + 2 * PANEL.pad}px`;
  // centred in its column: move it back onto whole pixels
  scr.style.transform = '';
  const r = scr.getBoundingClientRect();
  const dx = Math.round(r.left) - r.left, dy = Math.round(r.top) - r.top;
  if (dx || dy) scr.style.transform = `translate(${dx}px, ${dy}px)`;
  for (const el of g.querySelectorAll('.spr.pet')) {
    el.style.transform = '';
    // against its tile: the page may be sliding in (a transform on the grid)
    const p = el.getBoundingClientRect(), t = el.closest('.tile')?.getBoundingClientRect() || { left: 0, top: 0 };
    const ox = p.left - t.left, oy = p.top - t.top;
    const px = Math.round(ox) - ox, py = Math.round(oy) - oy;
    if (px || py) el.style.transform = `translate(${px}px, ${py}px)`;
  }
}

// Nothing on the deck yet: start one in a project, or add a session.
function drawEmptyDeck() {
  const free = h('div', { class: 'grid4 small' });
  for (let i = 0; i < SPOTS; i++) free.append(freeSpot(i, false));
  const projects = S.projects?.projects || [];
  const live = (S.live?.sessions || []).filter((s) => !s.onBoard);
  const start = sec('Start an agent', 'in a project', ['Projects', '#agents/projects'],
    projects.length ? h('div', { class: 'qlist' }, projects.slice(0, 4).map((p) => rrow(projectFace(p), p.tool ? TOOL_NAMES[p.tool] : 'Claude Code', p.name, `#start/0/${encodeURIComponent(p.name)}`)))
      : h('p', { class: 'txt' }, 'Projects are the folders your agents work in. Add one, then start agents in it from here.'),
    h('div', { class: 'actions' }, projects.length ? link(`Start in ${projects[0].name}`, `#start/0/${encodeURIComponent(projects[0].name)}`, 'p') : null, link('Add a project', '#agents/projects', projects.length ? '' : 'p')));
  const add = live.length ? sec('Or add a Claude session', `${live.length} running elsewhere`, null, blk(...live.map((s) => row(s.title || s.folder || 'Claude session', `${s.background ? 'in the background' : 'in a terminal'} · ${ago(s.started)}`, [
    btn('Add', (e) => busy(e.currentTarget, async () => { await commands.liveAdd(s.sessionId); await loadAll('state', 'live'); draw(true); }, 'Added to the deck'), '', { 'aria-label': `Add ${s.title || s.folder || 'this session'} to the deck` }),
  ], { name: true })))) : null;
  deck = null;
  return [h('header', { class: 'hd row2 lead-row' }, critter({ pose: 'idle', hat: { shape: 'propeller', color: 'blue' }, body: '#7A776F', cut: '#1A1A18', centre: true }),
    h('div', { class: 'hd' }, h('span', { class: 'eyebrow acc' }, 'Home'), h('h1', {}, 'Nothing on the deck ', h('em', {}, 'yet.')))),
  h('div', { class: 'deckrow' }, h('div', { class: 'deckmain narrow' }, free), h('div', { class: 'deckside wide' }, start, add))];
}

// Panel view: the page as the wall panel draws it, for a spare screen.
function drawPanel() {
  deck = null;
  const grid = h('div', { class: 'grid4 pgrid' }, panelCells(S.deckPage || 0));
  requestAnimationFrame(fitPanel);
  const leave = () => { S.panel = false; S.deckPage = Math.max(0, S.deckPage || 0); history.replaceState(null, '', location.pathname + location.hash); draw(true); };
  const legend = (cls, text) => h('div', { class: 'lg' }, h('span', { class: `sw4 ${cls}`, 'aria-hidden': 'true' }), h('span', { class: 'kl' }, text));
  return h('div', { class: 'panelview', role: 'dialog', 'aria-label': 'Panel view' },
    h('div', { class: 'pvbar' }, h('h1', { class: 'eyebrow acc' }, 'Panel view'), h('span', { class: 'sub' }, 'as the wall panel shows it'), h('span', { class: 'sp' }),
      seg('View', [{ value: 'grid', text: 'Grid' }, { value: 'panel', text: 'Panel' }], 'panel', (v) => { if (v === 'grid') { leave(); document.activeElement?.blur(); } }, { key: 'pview' }),
      h('button', { type: 'button', class: 'btn sm', 'data-k': 'pv-leave', onclick: leave }, icon('back', 14), 'Leave · Esc')),
    h('div', { class: 'pvbody' }, h('div', { class: 'pvside' }),
      h('div', { class: 'pvscreen' }, panelHead(), grid),
      h('div', { class: 'pvid' }, legend('w', 'needs you'), legend('r', 'context used'), legend('hg', 'hungry'), legend('i', 'idle'))),
    h('div', { class: 'pager pvpager' }, ...panelPager()));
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

// The deck in small, beside an agent: its page, the agent outlined.
function miniDeck(page, cur, landing) {
  const at = new Map(agentsList().map((a) => [a.slot, a]));
  const g = h('div', { class: 'mini', 'aria-label': `The deck, page ${page + 1}` });
  for (let i = 0; i < SPOTS; i++) {
    const slot = page * SPOTS + i;
    const a = at.get(slot);
    const isCur = (a && a.id === cur) || slot === landing;
    if (a) {
      const el = h('a', { href: `#agent/${encodeURIComponent(a.id)}`, class: `${a.status === 'waiting' ? 'w' : ''}${isCur ? ' cur' : ''}`.trim() || null, 'aria-label': agentName(a), title: agentName(a) });
      const spr = h('span', { class: 'spr c dk' });
      el.style.setProperty('--body', a.status === 'waiting' ? '#0A0A0A' : ['idle', 'exited', 'starting'].includes(a.status) ? '#7A776F' : '#FF4D00');
      el.style.setProperty('--cut', a.status === 'waiting' ? '#FF4D00' : '#141412');
      setFace(spr, a, a.status === 'waiting' ? 'wait' : 'idle');
      el.append(spr);
      g.append(el);
    } else g.append(h('a', { href: `#start/${slot}`, class: `f${isCur ? ' cur' : ''}`, 'aria-label': `Free spot ${i + 1}` }));
  }
  return g;
}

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
  const page = Math.floor((a.slot ?? 0) / SPOTS);
  const others = agentsList().filter((x) => asksYou(x) && x.id !== a.id);
  put(agentView.side, h('span', { class: 'kl' }, 'The deck'), miniDeck(page, a.id),
    others.length ? h('section', { class: 'sec' }, h('div', { class: 'rule' }, h('h2', {}, a.status === 'waiting' ? 'Next waiting' : 'Needs you')), h('div', { class: 'qlist' }, others.slice(0, 4).map(qrow))) : null);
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

// fitDeck narrows the deck (never widens it) so it keeps clear of the
// sidebar: the tiles get narrower and pets switch to their smaller whole-
// pixel size, never a fractional scale (that blurs the pixels).
function fitDeck(open) {
  const m = deck?.grid.isConnected ? deck.grid.parentElement : null;
  if (!m) return;
  const b = barEl();
  if (open && b.el.classList.contains('petv')) return; // the pet covers the deck: it keeps its size for the way back
  let max = '';
  if (open && window.innerWidth > 900) {
    // The sidebar's width as it will be, not as it is mid-slide: reading
    // offsetWidth while the pet view shrinks back gave the old, wide one.
    const w = Math.min(parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--bar')) || 480, window.innerWidth);
    const room = window.innerWidth - w - m.getBoundingClientRect().left - 24;
    max = `${Math.max(280, Math.floor(room))}px`;
  }
  m.style.maxWidth = max;
}
window.addEventListener('resize', () => { fitDeck(document.documentElement.classList.contains('barred')); fitPanel(); });

// barStep: ← and → while the sidebar is open go to the agent before or after.
function barStep(d) {
  const list = homeOrder();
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

// ---- Ready for you: pieces Boards and Updates use too ---------------------------------------

// rcard: the card for something ready for you.
function rcard(vis, eyebrow, title, meta, acts, cls = '') {
  return h('div', { class: `rcard ${cls}`.trim() },
    vis ? h('div', { class: 'vis' }, vis) : null,
    h('div', { class: 'bd' },
      h('span', { class: 'eyebrow acc2' }, eyebrow),
      title ? h('span', { class: 'ttl' }, title) : null,
      meta ? h('span', { class: 'meta' }, meta) : null,
      acts && acts.length ? h('div', { class: 'act' }, acts) : null));
}

async function installApp(el) {
  const j = await busy(el, () => commands.updateApply());
  if (j?.id) { putJob(j); S.appJob = j.id; await load('update'); draw(true); }
}

function waitingCard(d) {
  const how = d.connection === 'bluetooth' ? 'Over Bluetooth.' : d.connection === 'usb' ? 'Plugged in over USB.' : d.kind === 'network' ? 'Over the network.' : '';
  return rcard(devScreen(d, ''), 'Wants to join', d.name, [how, d.model ? `${d.model}.` : ''].filter(Boolean).join(' '), [
    btn('Approve', (e) => deviceAction(d, 'approve', {}, e.currentTarget, `${d.name} approved`), 'p'),
    btn('Not mine', (e) => deviceAction(d, 'remove', {}, e.currentTarget, `${d.name} removed`)),
  ]);
}

function newPortCard(p) {
  return rcard(h('span', { class: 'dash s72', 'aria-hidden': 'true' }, icon('usb', 26, 1.8)), 'New USB port', p.likely === 'esp32-usb' || p.likelyName ? 'ESP32 board' : 'USB serial port',
    `${p.path || p.id}. ${cap(portWords(p))}. Not opened yet.`, [
      btn('Set it up', () => { location.hash = `#new-board/${encodeURIComponent(p.id)}`; }, 'p'),
      btn('Not mine', (e) => portAction(p, 'forget', {}, e.currentTarget, 'It won\'t be asked about again')),
    ]);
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

// ---- a board's firmware: updates, progress, and a file of your own -------------

// fwText: the status line in the page's words.
function fwText(st) {
  switch (st.state) {
    case 'update':
    case 'local': return st.ready ? `${st.text} · ${st.note}` : st.text;
    case 'current': return `Up to date · ${st.latest} is the latest release`;
    case 'nokey': return `Release ${st.latest} is out · this copy installs firmware you build: agentctl firmware add <folder>`;
    case 'error': return 'Couldn\'t check for updates';
    default: return st.text;
  }
}

const jobLine = (d, j) => JobProgress({ device: d, job: j }).el;

// A firmware file picked on this computer goes to a target: a board of
// yours (the device calls, over USB or Wi-Fi), or in "Set up a new board"
// the board on a USB port that has no agents deck firmware yet (the port
// calls, a full image over USB). key names its state in S.file and its
// elements; about is the board's line in the confirmation.
function deviceFileTarget(d) {
  return {
    key: d.id, name: d.name, base: `/admin/v1/devices/${encodeURIComponent(d.id)}`,
    about: `${d.name}${d.model ? ` · ${d.model}` : ''} · runs ${d.firmware || 'unknown firmware'}`,
  };
}

function portFileTarget(p, id) {
  const fs = id.flashSize ? ` · ${Math.round(id.flashSize / 1048576)} MB flash` : '';
  return {
    key: `port-${p.id}`, name: 'the board', base: `/admin/v1/ports/${encodeURIComponent(p.id)}`, port: true,
    about: `${id.chip}${fs} on USB port ${p.id} · no agents deck firmware yet`,
    onJob: (job) => { if (S.nb && S.nb.port === p.id) S.nb.job = job.id; },
  };
}

// fileButton: the hidden file input and the button that opens it. note
// says why it can't be used now.
function fileButton(t, canFile, why, kind = '') {
  const input = h('input', {
    type: 'file', accept: '.bin,application/octet-stream', class: 'sr', id: `file-${t.key}`, tabindex: '-1', 'aria-hidden': 'true',
    onchange: (e) => { const f = e.currentTarget.files[0]; if (f) uploadFile(t, f); },
  });
  return [input, btn('Choose file…', () => input.click(), kind, {
    disabled: !canFile || !!S.file[t.key], 'data-k': `pick-${t.key}`, title: canFile ? 'Install a .bin you built or downloaded' : why,
    'aria-label': 'Install a firmware file', 'aria-describedby': canFile ? null : `fwn-${t.key}`,
  })];
}

const MAX_FILE = 32 * 1048576;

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

// filePanel: picking a file, what was read from it, and the confirmation.
function filePanel(t, st) {
  const close = () => { delete S.file[t.key]; draw(true); };
  const box = h('div', { class: `blk pad${st.stage === 'error' ? ' err' : ''}`, 'data-row': `file-${t.key}` });
  if (st.stage === 'reading') {
    box.append(h('p', { class: 'txt', role: 'status' }, `Reading ${st.name} (${mb(st.size)} MB)…`), note('Nothing is sent to the board until you confirm.'));
    return box;
  }
  if (st.stage === 'error') {
    box.append(h('span', { class: 'nm wrap' }, `${st.name} can't go on ${t.name}`), h('p', { class: 'txt', role: 'alert' }, st.error),
      note('Nothing was sent to the board.'),
      h('div', { class: 'actions' },
        btn('Pick another file', () => { delete S.file[t.key]; draw(true); $(`#file-${CSS.escape(t.key)}`)?.click(); }, 'p', { 'data-k': `fa-${t.key}` }),
        btn('Close', close, '', { 'data-k': `fx-${t.key}` })));
    return box;
  }
  const up = st.up;
  const wifi = up.via === 'wifi';
  const vId = `fv-${t.key}`;
  const facts = h('dl', { class: 'facts' },
    h('dt', {}, 'board'), h('dd', {}, t.about),
    h('dt', {}, 'file'), h('dd', {}, `${up.name} · ${mb(up.size)} MB · ${up.kind === 'app' ? 'app image' : 'full image'}`),
    h('dt', {}, 'chip'), h('dd', {}, up.chipChecked ? `${up.chip}, the same as the board's` : `${up.chip} (the board's chip isn't known here, so it isn't compared)`),
    h('dt', {}, 'version'), h('dd', {}, up.version ? `${up.version}, read from the file`
      : wifi ? h('span', {}, h('label', { for: vId, class: 'sr' }, 'Version the firmware reports'),
        h('input', { id: vId, type: 'text', value: st.version, placeholder: 'like 0.2.0-dev.5', maxlength: '23', autocomplete: 'off', spellcheck: 'false', 'data-k': vId,
          oninput: (e) => { st.version = e.currentTarget.value; } }))
        : 'not in the file'),
    h('dt', {}, 'how'), h('dd', {}, wifi
      ? 'Over Wi-Fi. The board downloads it over its encrypted connection, checks it and restarts into it. If it can\'t reach the deck afterwards, it goes back to the firmware it runs now.'
      : t.port ? 'Over USB, written at 0x0 through the cable: bootloader, partition table and app. Keep it plugged in; the screen stays dark until it restarts, then it pairs.'
        : 'Over USB, written at 0x0 through the cable. Keep it plugged in; the screen stays dark until it restarts.'));
  box.append(h('span', { class: 'eyebrow acc2' }, 'Install a firmware file'), h('span', { class: 'nm wrap' }, `Install ${up.name} on ${t.name}?`), facts);
  if (wifi && !up.version) {
    box.append(note('The file doesn\'t say its version. Type the one the firmware reports (AGENTS_DECK_VERSION when it was built), so the deck can tell when the board is back on it.'));
  }
  box.append(note('This file isn\'t checked against a release. Install it only if you built it or trust where it came from. The board still checks that the firmware is for it and arrived whole.', 'warn'));
  if (st.error) box.append(h('p', { class: 'note err', role: 'alert' }, st.error));
  box.append(h('div', { class: 'actions' },
    btn(wifi ? 'Install over Wi-Fi' : 'Install over USB', (e) => installFile(t, st, e.currentTarget), 'p', { 'data-k': `fi-${t.key}` }),
    btn('Cancel', close, '', { 'data-k': `fc-${t.key}` })));
  return box;
}

function portWords(p) {
  if (p.likely === 'esp32-usb') return 'looks like an ESP32-S3';
  if (p.likelyName) return `looks like an ESP32 board (${p.likelyName})`;
  return p.product || 'a USB serial port';
}

async function portAction(p, action, body, btnEl, okMsg) {
  const r = await busy(btnEl, () => commands.portAction(p.id, action, body), okMsg);
  await loadAll('ports', 'system');
  showSystem(S.system);
  draw(true);
  return r;
}

// ---- Boards: the tab bar, your boards, add a board, magic trick, USB ports ------------------

const TABS = [['', 'Your boards'], ['add', 'Add a board'], ['magic', 'Magic trick'], ['ports', 'USB ports']];

function boardTabs(cur) {
  const devs = S.devices?.devices || [];
  const boards = devs.filter((d) => d.kind === 'serial' && d.state !== 'waiting');
  const ports = (S.ports?.ports || []).filter((p) => p.state === 'new' || p.registered || p.state === 'ignored' || p.state === 'other');
  const counts = { '': boards.length, ports: ports.length };
  const nav = h('nav', { class: 'tabs', 'aria-label': 'Boards' });
  for (const [k, text] of TABS) {
    const c = counts[k];
    const hot = k === '' && boardsWaiting(S.system) > 0;
    nav.append(h('a', { href: k ? `#boards/${k}` : '#boards', class: k === 'magic' ? 'magic' : '', 'aria-current': k === cur ? 'page' : null },
      k === 'magic' ? icon('magic', 14) : null, text,
      c !== undefined ? h('span', { class: `c${hot ? ' hot' : ''}`, 'aria-label': hot ? `${boardsWaiting(S.system)} waiting` : `${c}` }, hot ? String(boardsWaiting(S.system)) : String(c)) : null));
  }
  return nav;
}

function boardCard(d) {
  const off = !d.online || d.state === 'revoked';
  const upd = hasUpdate(d) && !d.job;
  return h('a', { class: 'board', href: `#board/${encodeURIComponent(d.id)}`, 'aria-label': `${d.name}${upd ? ', update ready' : ''}` },
    h('span', { class: 'stage' }, h('span', {}, devScreen(d, 'lg'), upd ? h('span', { class: 'upd', 'aria-hidden': 'true' }, 'UPDATE') : null)),
    h('b', { class: off ? 'off' : '', title: d.name }, d.name),
    connChip(d));
}

function drawBoardsYours() {
  const out = [];
  const ports = S.ports.ports || [];
  const devs = S.devices.devices || [];
  const cards = [];
  devs.filter((x) => x.state === 'waiting').forEach((d) => cards.push(waitingCard(d)));
  ports.filter((x) => x.state === 'new').forEach((p) => cards.push(newPortCard(p)));
  if (cards.length) out.push(sec('Waiting for you', 'nothing opens a board until you say so', null, h('div', { class: 'pair' }, cards)));
  for (const j of S.jobList?.jobs || []) putJob(j);
  const boards = devs.filter((d) => d.kind === 'serial' && d.state !== 'waiting');
  const active = boards.some((d) => d.state === 'active');
  if (active && S.devices.releaseKey === false && !devs.some((d) => d.status?.state === 'local')) {
    out.push(h('div', { class: 'blk pad notice', 'data-k': 'nokey' },
      h('p', { class: 'ttl' }, 'This copy installs firmware you build on this computer, not releases.'),
      note('It was built from source, so it can\'t check that firmware from a release is genuine and never installs one. ' +
        'Build the firmware, then run agentctl firmware add <folder> with the folder the release script wrote: a board that runs an older version gets an Install button. ' +
        'A board\'s page also installs a single .bin.')));
  }
  if (active && S.devices.catalogError && !S.devices.latest) out.push(note(`Couldn't check for updates: ${S.devices.catalogError}`, 'err'));
  const online = boards.filter((d) => d.online).length;
  const grid = h('div', { class: 'boards' }, boards.map(boardCard),
    h('a', { class: 'board', href: '#boards/add' }, h('span', { class: 'stage' }, h('span', { class: 'dash s92', 'aria-hidden': 'true' }, icon('plus', 26, 1.8))),
      h('b', { class: 'off' }, 'ADD'), chip('USB · BT', 'off st')));
  const yours = sec('Your boards', boards.length ? `${online} of ${boards.length} online` : null, null, grid);
  if (!boards.length && !cards.length) {
    yours.append(note('No boards yet. Plug one in with a USB cable that carries data (many charging cables don\'t). It shows up here within a few seconds; nothing opens it until you say it\'s yours.'
      + (S.bt?.available ? ' A board with Bluetooth can be added without a cable: Add a board.' : '')));
  }
  out.push(yours);
  return out;
}

function drawBoardsAdd() {
  const bt = S.bt;
  const usb = h('div', { class: 'blk pad' }, h('div', { class: 'line top' }, ico('usb'), h('div', { class: 'grow' }, h('span', { class: 'nm' }, 'Plug it in over USB'),
    h('span', { class: 'txt' }, 'Use a cable that carries data. It shows up under Waiting for you, on Your boards, in a few seconds.'))));
  let btBlock;
  if (!bt) btBlock = h('div', { class: 'blk pad' }, h('span', { class: 'nm' }, 'Bluetooth'), note('This service has no Bluetooth.'));
  else if (!bt.available) {
    btBlock = h('div', { class: 'blk pad' }, h('div', { class: 'line' }, ico('bluetooth'), h('span', { class: 'nm wrap grow' }, 'Look for Bluetooth boards'), chip('Off', 'off st')),
      note(bt.why || 'Bluetooth isn\'t available.'), link('Network: Bluetooth', '#network', 'link small'));
  } else {
    const list = (S.btBoards?.boards || []);
    btBlock = h('div', { class: 'blk pad' },
      h('div', { class: 'line' }, ico('bluetooth'), h('div', { class: 'grow' }, h('span', { class: 'nm wrap' }, 'Look for Bluetooth boards'),
        h('span', { class: 'sub' }, bt.scanning ? 'Looking…' : 'A board in setup shows its name, deck- and six letters or digits, on its screen.')),
      bt.scanning ? chip('Looking', 'acc', null, { role: 'status' }) : null,
      toggle('Look for boards over Bluetooth', bt.scanning, (on, el) => btScan(on, el), { key: 'bt-scan' })));
    const adding = Object.keys(S.btAdd).filter((id) => !list.some((b) => b.id === id));
    for (const b of list) {
      if (b.device && S.jobs[S.btAdd[b.id]] && (S.devices?.devices || []).some((d) => d.id === b.device)) continue; // its page shows the add
      btBlock.append(nearbyRow(b));
    }
    for (const id of adding) { // a board being added that the list no longer shows
      const j = S.jobs[S.btAdd[id]];
      if (j) btBlock.append(addFlow({ id, name: 'the board' }, j));
    }
    if (bt.scanning && !list.length) btBlock.append(h('p', { class: 'note', role: 'status' }, 'Nothing yet. Put the board in setup from its screen and bring it closer.'));
  }
  return [sec('Add a board', null, null, h('div', { class: 'pair' }, usb, btBlock))];
}

function drawBoardsPorts() {
  const ports = S.ports.ports || [];
  const rows = [];
  for (const p of ports.filter((x) => x.state === 'new')) {
    rows.push(row(p.id, `New · ${portWords(p)} · not opened yet`, [
      btn('Set it up', () => { location.hash = `#new-board/${encodeURIComponent(p.id)}`; }, 'p'),
      btn('Not mine', (e) => portAction(p, 'forget', {}, e.currentTarget, 'It won\'t be asked about again')),
    ], { name: true, pic: ico('usb', 'acc') }));
  }
  for (const p of ports.filter((x) => x.registered)) {
    const meta = p.device ? `Registered · ${p.name || p.device}` : ({
      registered: 'Registered · waiting for the board to say hello',
      busy: `Registered · ${p.detail || 'in use by another program'}`,
      flashing: 'The service is writing to the board',
      unplugged: 'Registered · not plugged in',
    }[p.state] || p.detail || p.state);
    const right = [];
    if (p.state === 'flashing' && p.job) right.push(link('Show progress', `#flash/${p.job}`));
    if (!p.device && p.state !== 'flashing' && p.state !== 'unplugged') right.push(btn('Set it up', () => { location.hash = `#new-board/${encodeURIComponent(p.id)}`; }));
    if (p.state !== 'flashing') right.push(btn('Forget', (e) => portAction(p, 'forget', {}, e.currentTarget, 'The deck no longer opens it')));
    rows.push(row(p.id, meta, right, { name: true, off: p.state === 'unplugged', pic: ico('usb') }));
  }
  for (const p of ports.filter((x) => x.state === 'ignored' || x.state === 'other')) {
    rows.push(row(p.id, p.state === 'ignored' ? `You said it isn't a board · ${portWords(p)}` : cap(portWords(p)), [
      btn('It\'s a board', () => { location.hash = `#new-board/${encodeURIComponent(p.id)}`; }),
    ], { name: true, off: true, pic: ico('usb') }));
  }
  if (!rows.length) rows.push(h('div', { class: 'row thin' }, h('span', { class: 'txt dim' }, 'No USB serial ports right now.')));
  return [sec('USB ports', 'advanced', null, h('p', { class: 'txt' }, 'Forget a port, or tell the deck a port is a board.'), blk(...rows))];
}

function drawBoards() {
  const tab = TABS.some(([k]) => k === S.arg) ? S.arg : '';
  const body = { '': drawBoardsYours, add: drawBoardsAdd, magic: drawMagic, ports: drawBoardsPorts }[tab]();
  return [h('h1', { class: 'sr' }, 'Boards'), boardTabs(tab), ...body];
}

// ---- a board's page ------------------------------------------------------------------------

// The uplink preference: what the board uses when it isn't on USB.
const UPLINKS = [{ value: 'auto', text: 'Auto', icon: 'auto', title: 'USB, else Wi-Fi, else Bluetooth' }, { value: 'wifi', text: 'Wi-Fi', icon: 'wifi' }, { value: 'ble', text: 'Bluetooth', icon: 'bluetooth' }];

function upChip(u) {
  const cls = u.state === 'in use' ? 'ok' : u.state === 'connecting' ? 'acc' : (u.state === 'off' || u.state === 'not used' || u.state === 'not connected') ? 'off' : '';
  return chip(`${VIA[u.via] || u.via} ${u.state}`, cls, null, { title: u.detail || null, role: 'listitem' });
}

// lane: one way a board reaches this computer, as a tile: its icon, a dot
// for its state, a short word, and what it is on (the Wi-Fi's name).
function lane(ic, label, kind, word, sub, acts) {
  return h('div', { class: `lane ${kind}`, role: 'listitem', 'aria-label': `${label}: ${word}${sub ? `, ${sub}` : ''}` },
    h('div', { class: 'lhd' }, icon(ic, 18, 1.8), h('span', { class: 'ln' }, label)),
    h('div', { class: 'lst' }, dot(kind, word), h('span', {}, word)),
    sub ? h('span', { class: 'lsub', title: sub }, sub) : h('span', { class: 'lsub dim' }, '·'),
    acts && acts.filter(Boolean).length ? h('div', { class: 'lact' }, acts) : null);
}


function lanes(d) {
  const st = linkStates(d);
  const s = S.settings || {};
  const inHand = d.connection === 'usb' || d.connection === 'bluetooth';
  const out = [];
  out.push(lane('usb', 'USB', ...st.usb));
  if (st.wifi) {
    const [k, word] = st.wifi;
    const acts = [];
    if (d.online && inHand && d.canWifi !== false && S.open.wifi !== d.id) {
      if (s.wifi?.ssid && (d.wifi?.own || !d.wifi?.ssid)) acts.push(btn('Send', (e) => deviceAction(d, 'wifi', { useDefault: true }, e.currentTarget, (r) => r?.message || 'Sent'), 'xs', { title: `Send ${s.wifi.ssid} to it` }));
      acts.push(btn(d.wifi?.ssid ? 'Change' : 'Set up', () => { S.open.wifi = d.id; draw(); $(`#ssid-${CSS.escape(d.id)}`)?.focus(); }, 'xs', { title: 'Give it another Wi-Fi network' }));
    }
    out.push(lane('wifi', 'Wi-Fi', k, word, st.wifi[2], acts));
  }
  if (st.bluetooth) {
    const nb = (S.btBoards?.boards || []).find((x) => x.device === d.id);
    const acts = !d.bluetooth && !(nb && S.jobs[S.btAdd[nb.id]])
      ? [btn(S.btFind[d.id] ? 'Looking…' : 'Link', (e) => btAddFor(d, e.currentTarget), 'xs', { 'data-k': `btfor-${d.id}`, disabled: !!S.btFind[d.id], title: 'Add it over Bluetooth' })] : [];
    out.push(lane('bluetooth', 'Bluetooth', ...st.bluetooth, acts));
  }
  return h('div', { class: 'lanes', role: 'list', 'aria-label': `How ${d.name} reaches this computer` }, out);
}

// connectionTiles: the board page's Connection row: a tile per link, the
// preference off USB under them, the Wi-Fi form or Bluetooth flow when open.
function connectionTiles(d) {
  const content = [lanes(d)];
  if (d.hasBluetooth && d.state !== 'revoked') {
    const opts = UPLINKS.map((o) => (o.value === 'ble' && !d.bluetooth
      ? { ...o, disabled: true, title: 'Link it over Bluetooth first' } : o));
    content.push(h('div', { class: 'pref' }, h('span', { class: 'kl' }, 'Off USB'),
      seg(`When ${d.name} is off USB, use`, opts, d.uplinkPref || 'auto',
        (v) => deviceAction(d, 'uplink', { uplink: v }, null, `${d.name} uses ${UPLINKS.find((o) => o.value === v).text} off USB`),
        { key: `uplink-${d.id}` })));
  }
  for (const u of d.uplinks || []) {
    if (u.via === 'bluetooth' && u.state === 'connecting' && u.detail && u.detail !== 'waiting for it to come in range') content.push(h('p', { class: 'sub err' }, `Bluetooth: ${u.detail}`));
  }
  if (d.wifi?.note) content.push(h('p', { class: 'sub' }, `Wi-Fi: ${d.wifi.note}`));
  if (d.uplinkNote) content.push(h('p', { class: 'sub err' }, d.uplinkNote));
  const nb = (S.btBoards?.boards || []).find((b) => b.device === d.id);
  const job = nb && S.jobs[S.btAdd[nb.id]];
  const extra = S.open.wifi === d.id ? wifiForm(d, () => load('devices')) : job ? addFlow(nb, job) : null;
  return labelled('Connection', content, null, { extra });
}

function connectionLine(d) {
  const ups = d.uplinks || [];
  const content = [];
  if (ups.length) content.push(h('div', { class: 'chips', role: 'list', 'aria-label': `How ${d.name} reaches this computer` }, ups.map(upChip)));
  else content.push(h('span', { class: 'sub' }, d.online ? `Connected${VIA[d.connection] ? ` over ${VIA[d.connection]}` : ''}` : d.lastSeen ? `Last seen ${ago(d.lastSeen)}` : 'Never connected'));
  if (d.hasBluetooth && d.state !== 'revoked') {
    const opts = UPLINKS.map((o) => (o.value === 'ble' && !d.bluetooth
      ? { ...o, disabled: true, title: 'Add the board over Bluetooth on this computer first' } : o));
    content.push(h('div', { class: 'actions' }, h('span', { class: 'sub' }, 'Off USB, use'),
      seg(`When ${d.name} is off USB, use`, opts, d.uplinkPref || 'auto',
        (v) => deviceAction(d, 'uplink', { uplink: v }, null, `${d.name} uses ${UPLINKS.find((o) => o.value === v).text} off USB`),
        { key: `uplink-${d.id}` }),
      h('span', { class: 'sub' }, 'Auto: USB, else Wi-Fi, else Bluetooth.')));
  }
  // A Bluetooth link that keeps failing says why (the board forgot this
  // computer, and so on): the person has something to do.
  for (const u of ups) {
    if (u.via === 'bluetooth' && u.state === 'connecting' && u.detail && u.detail !== 'waiting for it to come in range') {
      content.push(h('p', { class: 'sub err' }, `Bluetooth: ${u.detail}`));
    }
  }
  if (d.uplinkNote) content.push(h('p', { class: 'sub err' }, d.uplinkNote));
  return labelled('Connection', content);
}

function wifiLine(d) {
  const s = S.settings || {};
  const inHand = d.connection === 'usb' || d.connection === 'bluetooth';
  let meta;
  if (d.wifi?.ssid) meta = `On ${d.wifi.ssid} · ${d.wifi.state || 'unknown'}.`;
  else if (d.canWifi === false && d.board) meta = 'This board has no Wi-Fi.';
  else meta = 'No Wi-Fi yet.';
  if (d.wifi?.note) meta += ` ${cap(d.wifi.note)}.`;
  const right = [];
  if (d.online && inHand && d.canWifi !== false && S.open.wifi !== d.id) {
    if (s.wifi?.ssid && (d.wifi?.own || !d.wifi?.ssid)) right.push(btn('Send Wi-Fi', (e) => deviceAction(d, 'wifi', { useDefault: true }, e.currentTarget, (r) => r?.message || 'Sent')));
    right.push(btn(d.wifi?.ssid ? 'Use another network' : 'Give it Wi-Fi', () => { S.open.wifi = d.id; draw(); $(`#ssid-${CSS.escape(d.id)}`)?.focus(); }));
  } else if (!inHand && d.canWifi !== false) meta += ' Change it while it is on USB or Bluetooth.';
  return labelled('Wi-Fi', h('span', { class: 'sub' }, meta), right, { extra: S.open.wifi === d.id ? wifiForm(d, () => load('devices')) : null });
}

function bluetoothLine(d) {
  const nb = (S.btBoards?.boards || []).find((b) => b.device === d.id);
  const job = nb && S.jobs[S.btAdd[nb.id]];
  if (job) return labelled('Bluetooth', h('span', { class: 'sub' }, 'Adding it over Bluetooth.'), null, { extra: addFlow(nb, job) });
  if (d.bluetooth) return labelled('Bluetooth', h('span', { class: 'sub' }, `Linked${d.bleState ? ` · ${d.bleState}` : ''}. For when there is no cable or Wi-Fi.`));
  return labelled('Bluetooth', h('span', { class: 'sub' }, S.btFind[d.id] ? 'Looking for it over Bluetooth…' : 'Not linked. For when there is no cable or Wi-Fi.'),
    [btn('Add over Bluetooth', (e) => btAddFor(d, e.currentTarget), '', { 'data-k': `btfor-${d.id}`, disabled: !!S.btFind[d.id] })]);
}

function firmwareLine(d) {
  const st = d.status;
  const content = [];
  if (d.job) content.push(jobLine(d, S.jobs[d.job]));
  else if (st) content.push(h('span', { class: `sub${st.state === 'error' ? ' err' : ''}` }, fwText(st)));
  else content.push(h('span', { class: 'sub' }, d.firmware ? `Runs ${d.firmware}.` : 'Its version isn\'t known.'));
  const t = deviceFileTarget(d);
  const canFile = (d.fileVia || []).length > 0;
  const upNote = st && (st.state === 'update' || st.state === 'local') && !st.ready ? st.note : '';
  if (upNote && upNote === d.fileNote) content.push(h('p', { class: 'sub', id: `fwn-${t.key}` }, `To update or install a file: ${upNote}.`));
  else {
    if (upNote) content.push(h('p', { class: 'sub' }, `${st.state === 'local' ? 'To install it' : 'To update'}: ${upNote}.`));
    if (!canFile && d.fileNote) content.push(h('p', { class: d.online ? 'sub' : 'sr', id: `fwn-${t.key}` }, `A firmware file: ${d.fileNote}.`));
  }
  const right = [...fileButton(t, canFile, d.fileNote)];
  if (d.connection === 'usb' && d.port) right.push(btn('Reinstall', () => { location.hash = `#new-board/${encodeURIComponent(d.port)}`; }, '', { title: 'Install the firmware again over the cable' }));
  return labelled('Firmware', content, right, { extra: S.file[t.key] ? filePanel(t, S.file[t.key]) : null });
}

function renameLine(d) {
  const nameId = `name-${d.id}`;
  const save = (e) => deviceAction(d, 'rename', { name: $(`#${CSS.escape(nameId)}`).value }, e?.currentTarget, 'Renamed').then(() => { S.open.rename = ''; draw(true); });
  return h('div', { class: 'rename' },
    h('label', { for: nameId, class: 'sr' }, 'Name'),
    h('input', { id: nameId, type: 'text', value: d.name, maxlength: '40', 'data-k': nameId, onkeydown: (e) => { if (e.key === 'Enter') save(); if (e.key === 'Escape') { S.open.rename = ''; draw(true); } } }),
    btn('Save', save, 'p'), btn('Cancel', () => { S.open.rename = ''; draw(true); }));
}

function drawBoard() {
  const d = (S.devices.devices || []).find((x) => x.id === S.arg);
  const backTo = d && d.kind === 'network' ? ['#network', 'Network'] : ['#boards', 'All boards'];
  const back = h('a', { class: 'btn link', href: backTo[0] }, icon('back', 14), backTo[1]);
  if (!d) return [back, head('Boards', 'Not here', 'any more.'), note('This board was removed, or the link is old.')];
  for (const j of S.jobList?.jobs || []) putJob(j);
  const st = d.status;
  const chips = [connChip(d)];
  if (d.online && VIA[d.connection]) chips[0] = chip(VIA[d.connection], 'ok', VIA_ICON[d.connection], { title: `Connected over ${VIA[d.connection]}` });
  if (d.firmware) chips.push(chip(`Firmware ${d.firmware}`));
  if (d.kind === 'network') chips.push(chip(scopeWords(d.scope), 'acc'));
  let side = null;
  if (d.state === 'waiting') {
    side = rcard(null, 'Wants to join', null, 'Approve it to show your deck on it.', [
      btn('Approve', (e) => deviceAction(d, 'approve', {}, e.currentTarget, `${d.name} approved`), 'p')], 'flat');
  } else if (hasUpdate(d) && !d.job) {
    side = rcard(null, 'Update ready', null, `${d.firmware || '?'} → ${st.latest}. ${cap(st.note || '')}.`, [
      btn(st.state === 'local' ? `Install ${st.latest}` : `Update to ${st.latest}`, (e) => updateDevice(d, e.currentTarget), 'p', {
        'data-k': `upd-${d.id}`, 'aria-label': st.state === 'local' ? `Install ${st.latest}, built on this computer, on ${d.name} ${st.note}` : null,
      })], 'flat');
  }
  const title = S.open.rename === d.id ? renameLine(d)
    : h('div', { class: 'nmrow' }, h('h1', { class: 'sm' }, d.name), d.state !== 'revoked' ? h('button', { type: 'button', class: 'btn link', 'data-k': `ren-${d.id}`, onclick: () => { S.open.rename = d.id; draw(); $(`#name-${CSS.escape(d.id)}`)?.select(); } }, 'Rename') : null);
  const header = h('header', { class: 'bhead' },
    h('span', { class: 'm6' }, devScreen(d, 'xl')),
    h('div', { class: 'grow' }, h('span', { class: 'eyebrow acc' }, d.model || (d.kind === 'network' ? 'Phone or panel' : d.type || 'Board')), title, h('div', { class: 'chips' }, chips)),
    side);
  if (S.open.rename === d.id) header.querySelector('.grow').prepend(h('h1', { class: 'sr' }, d.name));

  const rows = [];
  if (d.kind === 'serial' && d.state !== 'revoked') {
    rows.push(connectionTiles(d));
  } else {
    rows.push(labelled('Connection', h('div', { class: 'lanes', role: 'list' }, lane('wifi', 'Network', d.online ? 'on' : 'off', d.online ? 'connected' : d.lastSeen ? `seen ${ago(d.lastSeen)}` : 'never', null))));
  }
  if (d.state !== 'revoked') {
    rows.push(labelled('Access', seg(`What ${d.name} may do`, SCOPES, d.scope, (v) => deviceAction(d, 'scope', { scope: v }, null, `${d.name} may now: ${scopeLower(v)}`), { key: `scope-${d.id}` })));
  }
  if (d.state === 'active' && S.settings?.magic) rows.push(magicLine(d));
  if (d.kind === 'serial' && d.state === 'active') rows.push(firmwareLine(d));
  const foot = h('div', { class: 'actions end' }, d.state === 'revoked' ? h('span', { class: 'sub grow' }, 'Cut off: it can\'t connect any more.') : null,
    d.state !== 'revoked' ? btn('Cut it off', (e) => deviceAction(d, 'revoke', {}, e.currentTarget, `${d.name} can't connect any more`), 'd', { title: 'It stops connecting now, and stays in the list' }) : null,
    btn('Remove', (e) => deviceAction(d, 'remove', {}, e.currentTarget, `${d.name} removed`), 'd', { title: 'Forget it; it pairs again over USB' }));
  return [back, header, blk(...rows), foot];
}

// ---- Magic trick ---------------------------------------------------------------------------

const CORNERS = [
  { value: 'top-left', text: 'Top left' }, { value: 'top-right', text: 'Top right' },
  { value: 'bottom-left', text: 'Bottom left' }, { value: 'bottom-right', text: 'Bottom right' },
];

// roleOf: this device's part in the magic trick: giver, receiver or ''.
function roleOf(d) {
  const m = S.settings?.magic;
  if (!m) return '';
  if (m.giver === d.id) return 'giver';
  if (m.receiver === d.id) return 'receiver';
  return '';
}

// setRole gives d a part (or none). One giver and one receiver: picking a
// part for d takes it from the device that had it.
function setRole(d, role) {
  const m = S.settings?.magic;
  if (!m) return;
  const next = { ...m };
  if (next.giver === d.id) next.giver = '';
  if (next.receiver === d.id) next.receiver = '';
  if (role === 'giver') next.giver = d.id;
  if (role === 'receiver') next.receiver = d.id;
  if (!next.giver || !next.receiver) next.on = false; // it needs both
  patchSettings({ magic: next });
}

// pickSel: a choice in a list (atoms/Select.js).
const pickSel = (label, options, current, onChange, key, opts = {}) => Select({ label, options, current, onChange, key, disabled: opts.disabled, empty: opts.empty }).el;

// magicLine: the part and its corners, on the device's own page.
function magicLine(d) {
  const m = S.settings.magic;
  const role = roleOf(d);
  const save = (patch) => patchSettings({ magic: { ...m, ...patch } });
  const content = [seg(`${d.name}'s part in the magic trick`, [
    { value: '', text: 'Not in it' },
    { value: 'giver', text: 'Giver', title: 'Its agents fly to the receiver' },
    { value: 'receiver', text: 'Receiver', disabled: !d.motion, title: d.motion ? 'Knock on it to take the agents' : 'Needs a motion sensor (the 1.8 inch AMOLED)' },
  ], role, (v) => setRole(d, v), { key: `role-${d.id}` })];
  const corner = (label, key) => h('div', { class: 'actions' }, h('span', { class: 'kl' }, label), pickSel(`${d.name}: ${label}`, CORNERS, m[key], (v) => save({ [key]: v }), `${key}-${d.id}`));
  if (role === 'giver') content.push(corner('They leave to', 'giverLeave'), corner('They come back from', 'giverArrive'));
  if (role === 'receiver') content.push(corner('They arrive from', 'receiverArrive'), corner('They leave to', 'receiverLeave'));
  if (role && !m.on) content.push(h('span', { class: 'sub' }, 'The trick is off.'));
  return labelled('Magic trick', content, [h('a', { class: 'btn xs', href: '#boards/magic', title: 'Set up the magic trick' }, icon('magic', 13), 'Set up')]);
}

// The magic trick: a knock on the receiver (a board with a motion sensor)
// takes the agents the giver shows, the next knock gives them back. Off by
// default; while off, nothing happens.
function drawMagic() {
  const m = S.settings?.magic;
  if (!m) return [sec('Magic trick', null, null, note('This service has no magic trick: update agents deck.'))];
  const devs = (S.devices?.devices || []).filter((d) => d.state === 'active');
  const receivers = devs.filter((d) => d.motion);
  const save = (patch, el) => patchSettings({ magic: { ...m, ...patch } }, el);
  const ready = m.giver && m.receiver;
  const devOpts = (list) => list.map((d) => ({ value: d.id, text: d.name }));
  const giver = devs.find((d) => d.id === m.giver), receiver = devs.find((d) => d.id === m.receiver);
  const side = (eyebrow, words, dev, picker, corners) => h('div', { class: 'blk pad' },
    h('div', { class: 'grow' }, h('span', { class: 'eyebrow acc2' }, eyebrow), h('span', { class: 'sub' }, words)),
    h('div', { class: 'mrole' }, h('span', { class: 'm6' }, dev ? devScreen(dev, 'mid') : screen('', 'mid')),
      h('div', { class: 'pickcol' }, picker, ...corners)));
  const cornerPick = (label, key) => [h('span', { class: 'kl' }, label), pickSel(label, CORNERS, m[key], (v) => save({ [key]: v }), `magic-${key}`)];
  return [sec('Magic trick', 'knock to move agents', null,
    blk(h('div', { class: 'row' }, ico('magic', 'acc'),
      h('div', { class: 'grow' }, h('span', { class: 'ttl' }, 'Knock on the receiver to take the giver\'s agents'), h('span', { class: 'txt dim' }, ready ? 'Knock again to give them back. Off: nothing happens.' : 'Pick a giver and a receiver first.')),
      toggle('Magic trick', m.on, (on, el) => save({ on }, el), { disabled: !ready && !m.on }))),
    h('div', { class: 'pair' },
      side('Giver', 'Any screen. Its agents fly off, and their places stay empty until they come back.', giver,
        pickSel('Choose the giver', devOpts(devs.filter((d) => d.id !== m.receiver)), m.giver, (v) => save({ giver: v }), 'magic-giver', { empty: 'Choose a device' }),
        [...cornerPick('On the giver, they leave to', 'giverLeave'), ...cornerPick('On the giver, they come back from', 'giverArrive')]),
      side('Receiver', receivers.length ? 'A board with a motion sensor: you knock on it, the agents fly onto it.' : 'Needs a board with a motion sensor (the 1.8 inch AMOLED). Plug one in and it shows up here.', receiver,
        pickSel('Choose the receiver', devOpts(receivers.filter((d) => d.id !== m.giver)), m.receiver, (v) => save({ receiver: v }), 'magic-receiver', { empty: 'Choose a device', disabled: !receivers.length }),
        [...cornerPick('On the receiver, they arrive from', 'receiverArrive'), ...cornerPick('On the receiver, they leave to', 'receiverLeave')])),
    blk(...[
      'On the receiver, pull the menu down from the top edge and switch Magic trick on.',
      'Knock once on the receiver to take the agents.',
      'Knock again on its grid to give them back. Then switch it off in the same menu.',
    ].map((t, i) => h('div', { class: 'row thin' }, h('span', { class: 'num' }, String(i + 1)), h('span', { class: 'txt' }, t)))))];
}

// ---- Bluetooth: boards nearby, and adding one -------------------------------------------------

// signal: how well the computer hears a board, in words; the number in the tooltip.
function signal(rssi) {
  if (!rssi) return null;
  const w = rssi >= -60 ? 'strong' : rssi >= -75 ? 'ok' : 'weak';
  return h('span', { class: w === 'weak' ? 'err' : '', title: `${rssi} dBm` }, `signal ${w}`);
}

const labelOf = (id) => (S.devices?.devices || []).find((d) => d.id === id)?.name || id;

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

const ADD_STEPS = [
  ['connect', 'Connect to the board'],
  ['passkey', 'Type the code from the board'],
  ['connected', 'Paired: checking with the board'],
  ['done', 'Added'],
];

// addFlow: adding a board, step by step, from the job's events.
function addFlow(b, j) {
  const close = () => { delete S.btAdd[b.id]; draw(true); };
  const title = { running: `Adding ${b.name}`, done: `Added ${b.name}`, cancelled: `Stopped adding ${b.name}` }[j.state] || `Couldn't add ${b.name}`;
  const box = h('div', { class: `blk pad${j.state === 'failed' ? ' err' : ''}`, 'data-row': `bt-${b.id}` }, h('span', { class: 'eyebrow acc2' }, title));
  if (j.state === 'running') {
    if (j.stage === 'passkey') {
      box.append(h('p', { class: 'passkey', role: 'status' }, 'Type the code shown on the board into the window this computer opens.'),
        note('The board shows a 6-digit code and its name. The window is the computer\'s own: this page never sees the code.'));
    } else {
      box.append(h('p', { class: 'txt', role: 'status' }, j.message || 'Connecting…'));
    }
    const at = ADD_STEPS.findIndex(([k]) => k === j.stage);
    const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
    ADD_STEPS.forEach(([, text], i) => {
      const st = i < at ? '' : i === at ? 'cur' : 'todo';
      list.append(h('li', { class: st }, h('i', { 'aria-hidden': 'true' }), text, st === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
    });
    box.append(list, h('div', { class: 'actions' },
      btn('Cancel', (e) => busy(e.currentTarget, () => commands.jobCancel(j.id)), '', { 'data-k': `btc-${b.id}` })));
  } else if (j.state === 'done') {
    box.append(h('p', { class: 'txt', role: 'status' }, j.message || `${b.name} is one of your boards now.`),
      h('div', { class: 'actions' }, btn('Done', close, 'p', { 'data-k': `btd-${b.id}` })));
  } else {
    box.append(h('p', { class: 'txt', role: 'alert' }, j.state === 'cancelled' ? 'Stopped. Nothing was added.' : (j.error || j.message || 'It didn\'t work.')),
      note('Bring the board close, check that it still shows its name in setup, and try again. If it was paired with this computer before, remove it in System Settings, Bluetooth first.'),
      h('div', { class: 'actions' },
        btn('Try again', (e) => btAddBoard(b, e.currentTarget), 'p', { 'data-k': `btr-${b.id}` }),
        btn('Close', close, '', { 'data-k': `btx-${b.id}` })));
  }
  return box;
}

function nearbyRow(b) {
  const j = S.jobs[S.btAdd[b.id]];
  if (j) return addFlow(b, j);
  const right = [];
  let state;
  if (b.added) state = `Yours: ${labelOf(b.device)}`;
  else if (b.setup || b.boardId) {
    // Paired but not added here: a bond this computer may still hold (an
    // add that didn't finish). Adding it again needs no code then.
    if (b.setup) state = b.device ? `In setup · was ${labelOf(b.device)}` : 'In setup';
    else state = b.device ? `Paired, not added here · ${labelOf(b.device)}` : 'Paired with this computer or another';
    right.push(seg(`What ${b.name} may do`, SCOPES.slice(0, 2), S.btScope[b.id] || 'act', (v) => { S.btScope[b.id] = v; draw(); }, { key: `bts-${b.id}` }),
      btn('Add', (e) => btAddBoard(b, e.currentTarget), 'p', { 'data-k': `bta-${b.id}` }));
  } else state = 'Couldn\'t read it: bring it closer';
  const what = [b.model || b.board || 'a board', b.firmware ? `firmware ${b.firmware}` : ''].filter(Boolean).join(' · ');
  const sig = signal(b.rssi);
  const meta = h('span', {}, what, sig ? ' · ' : '', sig, ` · ${state}`);
  return h('div', { class: 'found', 'data-row': `bt-${b.id}` }, thumb(screen(boardOf(b.board), 'xs', !b.setup && !b.added)),
    h('div', { class: 'grow' }, h('span', { class: `nm${!b.setup && !b.added ? ' off' : ''}` }, b.name || b.id), h('span', { class: 'sub' }, meta)), ...right);
}

// ---- New board, and any flash in progress --------------------------------------------------

function stepsAt(n, show) {
  const ol = $('#nb-steps');
  ol.hidden = !show;
  ol.querySelectorAll('li').forEach((li) => {
    const s = Number(li.dataset.step);
    li.classList.toggle('past', s < n);
    if (s === n) li.setAttribute('aria-current', 'step'); else li.removeAttribute('aria-current');
  });
}

function bootHelp(extra) {
  return blk(row('Board not answering?', 'Hold BOOT, press RST, let go of BOOT, then try again. On boards without buttons, unplug it, hold BOOT while plugging it back in.', extra || []));
}

function boardCards(list, chosen, onPick) {
  const group = h('div', { class: 'cards', role: 'radiogroup', 'aria-label': 'Which board is it?' });
  list.forEach((b, i) => {
    const on = b.board === chosen;
    const spec = [b.flash_size ? `${Math.round(b.flash_size / 1048576)} MB` : null, b.wifi ? 'Wi-Fi' : 'USB only',
      b.source === 'local' ? `${b.version} built here` : null].filter(Boolean).join(' · ');
    group.append(h('button', {
      type: 'button', class: 'card', role: 'radio', 'aria-checked': on ? 'true' : 'false',
      tabindex: on || (!chosen && i === 0) ? '0' : '-1', 'data-k': `card-${b.board}`,
      onclick: () => onPick(b.board),
      onkeydown: (e) => radioKeys(e, group, (v) => onPick(v), list.map((x) => ({ value: x.board }))),
    }, h('span', { class: 'pic' }, screen(boardOf(`${b.board} ${b.name}`), '')), h('span', { class: 'nm' }, b.name), h('small', {}, spec)));
  });
  return group;
}

async function nbIdentify() {
  const nb = S.nb;
  nb.step = 2; nb.identity = null; nb.error = null; nb.looking = true;
  draw();
  try {
    nb.identity = await commands.portIdentify(nb.port);
    const id = nb.identity;
    const offers = nbOffers(id);
    if (id.board) nb.choice = id.board.board;
    else if (id.source === 'session' && id.local?.length) nb.choice = id.local[0].board;
    else if (offers.length === 1) nb.choice = offers[0].board;
  } catch (e) {
    nb.error = e;
  }
  nb.looking = false;
  if (S.nb === nb) draw();
}

// nbOffers: what can go on the board in "Set up a new board", one card per
// board: the latest release's (when this copy can install releases) or the
// build made on this computer, whichever is newer.
function nbOffers(id) {
  const out = id.releaseKey ? id.candidates.map((b) => ({ ...b, source: 'release' })) : [];
  for (const b of id.local || []) {
    const i = out.findIndex((x) => x.board === b.board);
    if (i < 0) out.push({ ...b, source: 'local' });
    else if (newerVersion(b.version, out[i].version)) out[i] = { ...b, source: 'local' };
  }
  return out;
}

// newerVersion: a is newer than b by semver precedence (0.2.0-dev.10 > 0.2.0-dev.7 > 0.1.1).
function newerVersion(a, b) {
  const parse = (v) => {
    const m = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+.*)?$/.exec(v || '');
    return m ? { n: [+m[1], +m[2], +m[3]], pre: m[4] ? m[4].split('.') : [] } : null;
  };
  const x = parse(a), y = parse(b);
  if (!x || !y) return false;
  for (let i = 0; i < 3; i++) if (x.n[i] !== y.n[i]) return x.n[i] > y.n[i];
  if (!x.pre.length || !y.pre.length) return !x.pre.length && y.pre.length > 0;
  for (let i = 0; i < Math.min(x.pre.length, y.pre.length); i++) {
    const p = x.pre[i], q = y.pre[i];
    if (p === q) continue;
    const pn = /^\d+$/.test(p), qn = /^\d+$/.test(q);
    if (pn && qn) return +p > +q;
    if (pn !== qn) return qn;
    return p > q;
  }
  return x.pre.length > y.pre.length;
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

function drawNewBoard() {
  const nb = S.nb;
  const p = (S.ports.ports || []).find((x) => x.id === nb.port);
  $('#h-newboard').textContent = 'Set up a new board';
  if (!p) {
    stepsAt(1, true);
    return [errorBox('This port isn\'t there any more. Is the board still plugged in?', () => load('ports').then(draw)), link('Back to Boards', '#boards')];
  }
  if (!p.registered) {
    stepsAt(1, true);
    return [
      blk(row(`USB port ${p.id}`, `${cap(portWords(p))}${p.vid ? ` · ${p.vid}:${p.pid}` : ''} · not opened yet`, [], { name: true, pic: ico('usb', 'acc') })),
      h('div', { class: 'blk pad' },
        h('p', { class: 'ttl' }, 'Is this one of your boards?'),
        note('Yes lets agents deck open this port and look at the board. It never opens a port you haven\'t said yes to.'),
        h('div', { class: 'actions' },
          btn('Yes, it\'s mine', async (e) => {
            const r = await busy(e.currentTarget, () => commands.portRegister(p.id));
            if (!r) return;
            await load('ports');
            nbIdentify();
          }, 'p', { 'data-k': 'nb-yes' }),
          btn('Not mine', async (e) => { await portAction(p, 'forget', {}, e.currentTarget, 'It won\'t be asked about again'); location.hash = '#boards'; }))),
    ];
  }
  if (!nb.identity && !nb.error && !nb.looking) { nbIdentify(); }
  stepsAt(2, true);
  if (nb.looking) {
    return [blk(row(`USB port ${p.id}`, 'Looking at the board. This takes a few seconds; its screen may flicker.', [], { name: true, pic: ico('usb', 'acc') })), h('p', { class: 'note', role: 'status' }, 'Asking the board…')];
  }
  if (nb.error) {
    const out = [errorBox(nb.error.message)];
    if (nb.error.data?.bootHelp) out.push(bootHelp([btn('Try again', () => nbIdentify(), 'p')]));
    else out.push(h('div', { class: 'actions' }, btn('Try again', () => nbIdentify(), 'p'), link('Cancel', '#boards')));
    return out;
  }
  const id = nb.identity;
  const out = [];
  if (id.source === 'session') {
    const d = id.device || {};
    out.push(blk(row(`${d.model || d.type || 'A board'} · firmware ${d.firmware || 'unknown'}`, `It already runs agents deck, as ${d.name || 'a board'}.${id.latest ? ` The latest firmware is ${id.latest}.` : ''}`, [], { name: true, pic: thumb(screen(boardOf(`${d.board || ''} ${d.type || ''}`), 'xs')) })));
  } else {
    const fs = id.flashSize ? ` · ${Math.round(id.flashSize / 1048576)} MB flash` : '';
    const n = nbOffers(id).length;
    const none = id.releaseKey ? 'No board in the latest release or built on this computer uses this chip.' : 'No firmware built on this computer is for this chip.';
    out.push(blk(row(`${id.chip}${fs}`, `No agents deck firmware on it yet. ${n === 0 ? none : n === 1 ? 'One board matches this chip.' : `${n} boards match this chip.`}`, [], { name: true, pic: ico('board') })));
  }
  if (id.note) out.push(note(id.note));
  // A file from this computer: through the board's own calls when it runs
  // agents deck, else through the port's (a full image for a blank chip).
  const dev = id.source === 'session' ? id.device : null;
  const ft = dev ? { ...deviceFileTarget(dev), onJob: (job) => { if (S.nb === nb) nb.job = job.id; } }
    : id.source === 'probe' ? portFileTarget(p, id) : null;
  const canFile = dev ? (dev.fileVia || []).length > 0 : !!ft;
  const fileNote = dev ? (dev.fileNote || 'approve the board first') : '';
  const offers = nbOffers(id);
  if (offers.length) out.push(sec('Which board is it?', offers.length === 1 ? 'one fits' : `${offers.length} fit this chip`, null, boardCards(offers, nb.choice, (v) => { nb.choice = v; draw(); })));
  if (!id.releaseKey && !offers.length) {
    out.push(note('This copy of agents deck was built from source, so it can\'t check firmware downloaded from a release and won\'t install it. ' +
      'Firmware you build on this computer installs in one click: run agentctl firmware add <folder> with the folder the release script wrote, then look at the board again. ' +
      'Or install a single .bin you built or downloaded with Choose file below.'));
    if (!dev && id.candidates.length) {
      out.push(note(`Pick the full image, the one written at 0x0: from a release, ${id.candidates.map((b) => `agents-deck-${b.board}-<version>.bin`).join(' or ')}.`));
    }
    out.push(note('By hand in a terminal, agentctl flash <port> <image.bin> does the same.'));
  }
  if (ft && !canFile && fileNote) out.push(h('p', { class: 'note', id: `fwn-${ft.key}` }, `To install a firmware file: ${fileNote}.`));
  const chosen = offers.find((b) => b.board === nb.choice);
  const label = !chosen ? 'Pick the board first'
    : chosen.source === 'local' ? `Install ${chosen.version}, built on this computer` : `Install firmware ${chosen.version || id.latest}`;
  if (chosen && chosen.source === 'local') {
    out.push(note(`${chosen.name} ${chosen.version} was built on this computer (agentctl firmware add). ` +
      'It isn\'t a release, so no signature is checked; its files are checked against the manifest that came with them. The full image is written at 0x0 over the cable.'));
  }
  const acts = [];
  if (offers.length) acts.push(btn(label, (e) => nbInstall(e.currentTarget, chosen), 'p', { disabled: !chosen, 'data-k': 'nb-install' }));
  if (ft) acts.push(...fileButton(ft, canFile, fileNote, offers.length ? '' : 'p'));
  acts.push(link('Cancel', '#boards'));
  out.push(h('div', { class: 'actions' }, ...acts,
    offers.length ? h('span', { class: 'sub' }, 'Picked the wrong one? Nothing breaks: install again with the right board.') : null));
  if (ft && S.file[ft.key]) out.push(filePanel(ft, S.file[ft.key]));
  return out;
}

const FLASH_STEPS = [
  { at: ['download'], todo: (j) => `Download firmware ${j.version || ''} from GitHub`, done: (j) => `Downloaded firmware ${j.version || ''}`, side: (j) => (j.steps?.[0]?.match(/\(([^)]+)\)/) || [])[1] || '' },
  { at: ['download'], todo: () => 'Check its signature and checksum', done: () => 'Checked its signature and checksum', side: () => 'ok' },
  { at: ['connect'], todo: () => 'Board answers in install mode', done: () => 'Board answered in install mode', side: (j) => j.chip || S.nb?.identity?.chip || '' },
  { at: ['erase', 'write'], todo: () => 'Write', done: () => 'Written', side: () => '' },
  { at: ['verify'], todo: () => 'Verify what was written', done: () => 'Verified what was written', side: () => '' },
  { at: ['reset'], todo: () => 'Restart and pair', done: () => 'Restarted', side: () => '' },
];
const STAGE_ORDER = ['download', 'connect', 'erase', 'write', 'verify', 'reset'];

function timeLeft(j) {
  if (j.stage !== 'write' || !j.total || !j.done) { delete S.rates[j.id]; return ''; }
  const now = Date.now();
  const r = S.rates[j.id];
  if (!r) { S.rates[j.id] = { t: now, done: j.done }; return ''; }
  const rate = (j.done - r.done) / ((now - r.t) / 1000);
  if (!(rate > 0)) return '';
  const s = Math.round((j.total - j.done) / rate);
  return s < 60 ? ` · about ${Math.max(5, Math.round(s / 5) * 5)} seconds left` : ` · about ${Math.round(s / 60)} minutes left`;
}

// otaSteps: the stages a board reports while it updates over Wi-Fi.
const OTA_STEPS = ['offered', 'downloading', 'verifying', 'restarting', 'done'];
function otaSteps(j) {
  const at = OTA_STEPS.indexOf(j.stage);
  const text = {
    offered: 'Offered to the board', downloading: 'The board downloads it', verifying: 'The board checks it',
    restarting: 'The board restarts into it', done: `Back online with ${j.version}`,
  };
  const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
  OTA_STEPS.forEach((k, i) => {
    let st = 'todo';
    if (j.state === 'done' || i < at) st = 'done';
    else if (i === at && j.state === 'running') st = 'cur';
    else if (i === at) st = 'bad';
    list.append(h('li', { class: st === 'done' ? '' : st }, h('i', { 'aria-hidden': 'true' }), text[k],
      k === 'downloading' && (st === 'cur' || st === 'bad') && j.stage === 'downloading' ? h('span', {}, `${Math.max(0, Math.round((j.percent - 5) * 100 / 80))}%`) : null,
      st === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
  });
  return list;
}

function progressBlock(j, what, foot) {
  const bar = h('div', {});
  bar.style.width = `${j.percent}%`;
  return h('div', { class: 'blk pad progress' },
    h('div', { class: 'big' }, h('div', { class: 'pct' }, `${j.percent}%`), h('div', { class: 'what' }, what)),
    h('div', { class: 'bar', role: 'progressbar', 'aria-label': j.message || 'Installing firmware', 'aria-valuenow': j.percent, 'aria-valuemin': '0', 'aria-valuemax': '100' }, bar),
    foot);
}

function doneBlock(text, acts) {
  return h('div', { class: 'rcard flat', role: 'status' }, h('div', { class: 'bd' }, h('span', { class: 'eyebrow acc2' }, 'Done'), h('span', { class: 'meta' }, text), h('div', { class: 'act' }, acts)));
}

function drawFlash() {
  const j = S.jobs[S.arg];
  if (!j) {
    stepsAt(0, false);
    return [h('p', { class: 'note' }, 'Loading…')];
  }
  const dev = (S.devices?.devices || []).find((d) => d.id === j.device);
  const fromSetup = S.nb && S.nb.job === j.id;
  const known = [...(S.nb?.identity?.candidates || []), ...(S.nb?.identity?.local || [])];
  const boardName = known.find((b) => b.board === j.board)?.name || dev?.model || j.board || 'the board';
  $('#h-newboard').textContent = j.file ? `${j.state === 'done' ? 'Installed' : 'Installing'} ${j.file} on ${dev?.name || j.device || boardName}`
    : j.kind === 'board-update' ? `${j.state === 'done' ? 'Updated' : 'Updating'} ${dev?.name || j.device}` : `${j.state === 'done' ? 'Installed on' : 'Installing on'} ${boardName}`;
  const ended = j.state !== 'running';
  stepsAt(ended && j.state === 'done' ? 4 : 3, fromSetup);
  const out = [];
  const backBtn = (cls = '') => link(dev ? `Back to ${dev.name}` : 'Back to Boards', dev ? `#board/${encodeURIComponent(dev.id)}` : '#boards', cls);
  if (!j.port && j.kind === 'board-update') { // over the air: the board downloads it itself
    if (!ended) {
      out.push(progressBlock(j, `over Wi-Fi · ${j.file ? `${j.file} as ` : ''}${j.version}`, [
        h('div', { class: 'txt', role: 'status' }, j.message),
        note('The board keeps showing your agents while it downloads. If the new firmware doesn\'t reach the deck, it goes back to the old one by itself.')]));
      out.push(otaSteps(j));
      out.push(h('div', { class: 'actions' }, btn('Stop following', (e) => busy(e.currentTarget, () => commands.jobCancel(j.id)))));
    } else if (j.state === 'done') {
      out.push(otaSteps(j));
      out.push(doneBlock(j.message, [backBtn('p')]));
    } else {
      out.push(otaSteps(j));
      out.push(errorBox(j.state === 'cancelled' ? 'Stopped following the board. It may still finish the update by itself.' : j.error));
      out.push(backBtn());
    }
    return out;
  }
  const words = { download: 'downloading', connect: 'waiting for the board', erase: 'erasing', write: 'writing', verify: 'checking', reset: 'restarting' }[j.stage] || j.stage || '';
  // "writing 0.4 of 1.8 MB": the stage, then how far into it (the big
  // number is the whole job, download and checks included).
  const size = j.total && j.done && (j.stage === 'write' || j.stage === 'verify') ? ` ${mb(j.done)} of ${mb(j.total)} MB` : '';
  if (!ended) out.push(progressBlock(j, `${words}${size}${timeLeft(j)}`, h('div', { class: 'txt' }, 'Keep the cable plugged in. The board\'s screen stays dark until it restarts.')));
  const cur = STAGE_ORDER.indexOf(j.stage);
  const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
  // A file picked on this computer, or a build made on it: no download and
  // no signature to check.
  const pre = j.file || j.source === 'local' ? 1 : 2;
  const steps = j.file ? [{ at: ['download'], todo: () => `Use ${j.file}`, done: () => `Used ${j.file}`, side: () => 'not checked against a release' }, ...FLASH_STEPS.slice(2)]
    : j.source === 'local' ? [{ at: ['download'], todo: () => `Use ${j.version}, built on this computer`, done: () => `Used ${j.version}, built on this computer`, side: () => 'checked against its manifest' }, ...FLASH_STEPS.slice(2)]
      : FLASH_STEPS;
  steps.forEach((s, i) => {
    const at = Math.min(...s.at.map((x) => STAGE_ORDER.indexOf(x)));
    const last = Math.max(...s.at.map((x) => STAGE_ORDER.indexOf(x)));
    let state = 'todo';
    if (j.state === 'done' || cur > last || (i < pre && cur > 0)) state = 'done';
    else if (cur >= at && cur <= last && !ended) state = 'cur';
    const text = state === 'done' ? s.done(j) : s.todo(j);
    list.append(h('li', { class: state === 'done' ? '' : state }, h('i', { 'aria-hidden': 'true' }), text,
      state === 'done' ? h('span', {}, s.side(j)) : null,
      state === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
  });
  out.push(list);
  if (j.state === 'done') {
    const b = known.find((x) => x.board === j.board);
    out.push(doneBlock(j.file ? `${dev?.name || j.device || (j.board ? boardName : 'The board')} restarts into ${j.file}, pairs and shows your agents in a few seconds.` : `${boardName} runs agents deck ${j.version || ''}. It restarts, pairs and shows your agents in a few seconds.`, [
      b && b.wifi ? link('Give it Wi-Fi', '#network') : null,
      link('Back to Boards', '#boards', 'p')]));
  } else if (ended) {
    out.push(errorBox(j.state === 'cancelled' ? j.message : `It didn't work: ${j.error}`));
    out.push(bootHelp([
      link('Back to Boards', '#boards'),
      j.port && j.kind === 'flash' && !j.file ? btn('Try again', async (e) => {
        const job = await busy(e.currentTarget, () => commands.portFlash(j.port,
          j.source === 'local' ? { board: j.board, version: j.version, source: 'local' } : { board: j.board, version: j.version }));
        if (job?.id) { putJob(job); if (S.nb) S.nb.job = job.id; location.hash = `#flash/${job.id}`; }
      }, 'p') : null,
    ]));
  } else {
    out.push(bootHelp([btn('Stop', (e) => busy(e.currentTarget, () => commands.jobCancel(j.id)), '', { 'data-k': 'flash-stop' })]));
  }
  return out;
}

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
  const el = tileIn(a, mapTileEls, false);
  const t = mapTileEls.get(a.id);
  const half = look === 'half';
  if ((t.spr.dataset.half || '') !== (half ? t.spr.dataset.pose : '')) {
    if (!half) {
      delete t.spr.dataset.pose;
      tileIn(a, mapTileEls, false);
    } else {
      const svg = t.spr.querySelector('svg');
      if (svg) dimDrawing(svg);
    }
    t.spr.dataset.half = half ? t.spr.dataset.pose : '';
  }
  const chip = tileClass(a) === 'wait' ? '#0A0A0A' : chipColor(a);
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
router.add('home', { body: 'home-body', draw: drawHome, needs: ['update', 'devices', 'ports', 'state'], extras: ['projects', 'live', 'telegram'], top: false });
router.add('map', { body: 'map-body', draw: drawMap, needs: ['state'], extras: ['projects'] });
router.add('agent', { body: 'agent-body', draw: drawAgent, needs: ['state'], extras: ['accounts', 'telegram'], nav: 'home', top: false, back: '#home' });
router.add('start', { body: 'start-body', view: startPage, props: startProps, needs: ['projects', 'agents', 'state', 'live'], nav: 'home', top: false, back: '#home' });
router.add('general', { body: 'general-body', view: generalPage, props: generalProps, needs: ['settings'], still: true });
router.add('agents', { body: 'agents-body', view: agentsPage, props: agentsProps, needs: ['agents', 'live', 'settings'], extras: ['mcp', 'projects', 'state', 'cpu', 'system'] });
router.add('telegram', { body: 'telegram-body', view: telegramPage, props: telegramProps, needs: ['state'], extras: ['telegram'] });
router.add('boards', { body: 'boards-body', draw: drawBoards, ...BOARD_READS });
// A board on the network is under Network in the menu.
router.add('board', {
  body: 'board-body', draw: drawBoard, ...BOARD_READS,
  nav: (arg) => ((S.devices?.devices || []).find((x) => x.id === arg)?.kind === 'network' ? 'network' : 'boards'),
});
router.add('newboard', { body: 'newboard-body', draw: drawNewBoard, needs: ['ports', 'devices'], nav: 'boards' });
router.add('flash', { body: 'newboard-body', draw: drawFlash, needs: ['devices', 'ports'], section: 'newboard', nav: 'boards' });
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
  if (!initial && page === 'home' && S.page === 'home' && arg !== S.arg && (deck?.grid.isConnected || (S.panel && $('.pgrid')))) {
    const opening = !S.arg && arg;
    S.arg = arg;
    if (S.panel) updatePanel(); else updateDeck();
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
  if ((page === 'home' && deck?.grid.isConnected) || (page === 'agent' && agentView)) updateDeck();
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
    else if (S.page === 'home' && S.panel) updatePanel();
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
// that asks, ← and → turn the deck's pages.
document.addEventListener('keydown', (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName || '');
  if (e.key === 'Escape') {
    if (S.page === 'home' && S.arg && petOpen()) { openPet(false); return; } // the pet: back to the chat
    if (S.page === 'home' && S.arg && (!typing || bar?.el.contains(document.activeElement))) { document.activeElement?.blur(); closeBar(); return; }
    if (S.page === 'home' && S.panel) { S.panel = false; draw(true); return; }
    const back = router.page(S.page)?.back;
    if (back && !typing) location.hash = back;
    return;
  }
  // A digit is taken only while the agent asks: answer says so.
  if (!typing && S.page === 'agent' && agentView?.details && /^[1-9]$/.test(e.key) && agentView.details.answer(e.key)) e.preventDefault();
  if (!typing && barPage() && bar?.id && bar.details && /^[1-9]$/.test(e.key) && bar.details.answer(e.key)) e.preventDefault();
  if (!typing && barPage() && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) { e.preventDefault(); barStep(e.key === 'ArrowRight' ? 1 : -1); return; }
  const inSwitch = document.activeElement?.getAttribute('role') === 'radio' && !document.activeElement.closest('.pager, .pvbar');
  if (!typing && S.page === 'home' && (e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !inSwitch && !byProject()) {
    e.preventDefault();
    const next = (S.deckPage || 0) + (e.key === 'ArrowRight' ? 1 : -1);
    if (next >= (S.panel ? NEEDS : 0) && next < pageCount()) goPage(next);
  }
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
