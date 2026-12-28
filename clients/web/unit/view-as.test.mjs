// Viewing another machine (rules/view.js, data/queries.js, data/client.js,
// the View* components, pages/viewing.js): every state the switcher, the
// prompt, the banner and the password card can be in; that names and words
// from another machine only ever go in as text; and that a view password
// is in one request's body and nowhere else: not the address, not storage,
// not a log, not the page.
//
// A small stand-in for the DOM and for fetch. Plain Node, no packages:
// node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

class El {
  constructor(tag, text = '') {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.on = {}; this._text = text; this.className = '';
    this.value = ''; this.disabled = false; this.hidden = false; this.isConnected = true; this.styles = {};
    this.style = { setProperty: (k, v) => { this.styles[k] = v; } };
    const names = () => this.className.split(/\s+/).filter(Boolean);
    this.classList = {
      add: (c) => { if (!names().includes(c)) this.className = [...names(), c].join(' '); },
      remove: (c) => { this.className = names().filter((x) => x !== c).join(' '); },
      toggle: (c, on) => { if (on) this.classList.add(c); else this.classList.remove(c); },
      contains: (c) => names().includes(c),
    };
  }
  get textContent() { return this._text; }
  set textContent(v) { this._text = String(v); this.children = []; }
  setAttribute(k, v) { this.attrs[k] = String(v); if (k === 'disabled') this.disabled = true; }
  getAttribute(k) { return this.attrs[k] ?? null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(k, fn) { this.on[k] = fn; }
  append(...c) { this.children.push(...c); }
  replaceChildren(...c) { this.children = c; }
  matches() { return false; }
  closest() { return null; }
  contains(x) { return all(this).includes(x); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  querySelectorAll(sel) {
    const m = /^\[data-k="([^"]+)"\]$/.exec(sel);
    if (m) return all(this).filter((x) => x.attrs['data-k'] === m[1]);
    if (sel.startsWith('#')) return all(this).filter((x) => x.attrs.id === sel.slice(1));
    if (sel === '.page') return [this];
    return [];
  }
  focus() { globalThis.document.activeElement = this; }
  getBoundingClientRect() { return { left: 16, bottom: 120 }; }
}
const all = (el) => [el, ...el.children.flatMap((c) => all(c))];
// What a person reads: the text, without what is hidden from a screen reader (a machine's letter, an icon).
const text = (el) => (el.attrs['aria-hidden'] === 'true' ? '' : [el.textContent, ...el.children.map((c) => text(c))].join(' ').replace(/\s+/g, ' ').trim());
const byKey = (el, k) => all(el).find((x) => x.attrs['data-k'] === k);
const byClass = (el, c) => all(el).filter((x) => x.classList.contains(c));
const tags = (el) => all(el).map((x) => x.tagName);

globalThis.Node = El;
globalThis.document = { createElement: (t) => new El(t), createElementNS: (_, t) => new El(t), createTextNode: (s) => new El('#text', s), createDocumentFragment: () => new El('frag'), activeElement: null, hidden: false };
globalThis.CSS = { escape: (s) => s };

// Everything that could keep or show a password, watched.
const kept = [];
const store = () => ({ setItem: (k, v) => kept.push(`storage ${k}=${v}`), getItem: () => null, removeItem() {} });
globalThis.localStorage = store();
globalThis.sessionStorage = store();
for (const k of ['log', 'info', 'warn', 'error', 'debug']) console[k] = (...a) => kept.push(`console ${a.join(' ')}`);
globalThis.location = { hash: '#home', search: '', href: 'http://127.0.0.1/#home' };
globalThis.history = { replaceState: (_, __, url) => kept.push(`address ${url}`), pushState: (_, __, url) => kept.push(`address ${url}`) };

const requests = [];
let answer = () => ({ status: 200, body: {} });
globalThis.fetch = async (url, o = {}) => {
  requests.push({ url: String(url), method: o.method || 'GET', body: o.body || '' });
  const a = answer(String(url), o.method || 'GET');
  return new Response(JSON.stringify(a.body), { status: a.status, headers: { 'Content-Type': 'application/json' } });
};

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const load = (p) => import(new URL(p, statics).href);
const rules = await load('rules/view.js');
const queries = await load('data/queries.js');
const client = await load('data/client.js');
const commands = await load('data/commands.js');
const { ViewSwitcher } = await load('organisms/ViewSwitcher.js');
const { ViewBanner } = await load('organisms/ViewBanner.js');
const { ViewPasswordCard } = await load('organisms/ViewPasswordCard.js');
const { ViewPrompt } = await load('molecules/ViewPrompt.js');
const { PasswordField } = await load('atoms/PasswordField.js');
const { Viewing } = await load('pages/viewing.js');

const NOW = Date.parse('2026-12-28T10:00:00Z');
const PASSWORD = 'correct horse battery staple';
const EVIL = '<img src=x onerror=alert(1)>';
const machines = (over = {}) => ({
  enabled: true, name: 'attic', color: 1, words: { away: 'out of reach' }, viewPassword: { set: false },
  machines: [
    { name: 'garage', color: 2, reachable: true, version: '0.9.0', view: 'on', caFingerprint: 'sha256:8d316a0cf4b297e5aa' },
    { name: 'studio', color: 5, reachable: false, awaySince: new Date(NOW - 180e3).toISOString(), version: '0.9.0', view: 'on' },
    { name: 'cellar', color: 3, reachable: true, version: '0.9.0', view: 'off' },
    { name: 'porch', color: 4, reachable: true, version: '0.7.2', view: 'old' },
    { name: 'shed', color: 6, reachable: true, version: '0.9.0', view: 'on' },
  ],
  ...over,
});
const tick = (ms = 20) => new Promise((r) => setTimeout(r, ms));

// ---- the rules

test('the switcher: one row per machine, and why one can\'t be viewed', () => {
  const rows = rules.rowsOf(machines(), [{ id: 'a' }, { id: 'b', machine: 'garage', machineTag: 'g' }], { locks: { shed: NOW + 900e3 }, here: 'Mac', platform: 'macOS', now: NOW });
  const by = Object.fromEntries(rows.map((r) => [r.name, r]));
  assert.deepEqual(rows.map((r) => r.kind), ['self', 'open', 'away', 'off', 'old', 'locked']);
  assert.equal(by.attic.title, 'attic · this Mac');
  assert.equal(by.attic.sub, 'macOS · 1 agent');
  assert.equal(by.attic.on, true);
  assert.equal(by.garage.disabled, false);
  assert.equal(by.garage.sub, '1 agent · online');
  assert.equal(by.studio.tag, 'out of reach');
  assert.equal(by.studio.disabled, true);
  assert.equal(by.cellar.tag, 'viewing off');
  assert.equal(by.porch.tag, 'needs an update');
  assert.match(by.porch.sub, /0\.7\.2 · update it first/);
  assert.match(by.shed.tag, /^locked until \d\d:\d\d$/);
  assert.equal(by.shed.bad, true);
  for (const r of rows.slice(2)) assert.equal(r.disabled, true, r.name);
  // A lock that ran out no longer shows; the machine on screen is the one marked.
  const later = rules.rowsOf(machines(), [], { locks: { shed: NOW - 1 }, viewing: 'garage', viewedPlatform: 'Linux', now: NOW });
  assert.equal(later.find((r) => r.name === 'shed').kind, 'open');
  assert.equal(later.find((r) => r.name === 'garage').on, true);
  assert.equal(later.find((r) => r.name === 'garage').note, 'Linux');
  assert.equal(later[0].on, false);
});

test('what a refused password says', () => {
  const e = (status, data) => ({ status, message: data.error || '', data });
  assert.deepEqual(rules.problemOf(e(403, { reason: 'wrong', left: 2 }), 'garage', NOW), { kind: 'wrong', text: 'Wrong password. 2 tries left.' });
  assert.equal(rules.problemOf(e(403, { reason: 'wrong', left: 1 }), 'garage', NOW).text, 'Wrong password. 1 try left.');
  assert.equal(rules.problemOf(e(403, { reason: 'wrong' }), 'garage', NOW).text, 'Wrong password.');
  const until = new Date(NOW + 900e3).toISOString();
  const locked = rules.problemOf(e(429, { reason: 'locked', retryAfter: 900, until }), 'garage', NOW);
  assert.equal(locked.kind, 'locked');
  assert.equal(locked.until, NOW + 900e3);
  assert.match(locked.text, /^Too many wrong passwords\. Try again at \d\d:\d\d\.$/);
  // No time, or one in the past: the wait in seconds counts.
  assert.equal(rules.problemOf(e(429, { reason: 'locked', retryAfter: 60 }), 'garage', NOW).until, NOW + 60e3);
  assert.equal(rules.problemOf(e(429, { reason: 'locked', until: 'never', retryAfter: -4 }), 'garage', NOW).until, NOW + 1000);
  assert.equal(locked.all, false);
  assert.equal(rules.lockedNote('garage', 'Mac', false), 'Only this Mac is locked out of garage. Only time lifts the lock.');
  // Every machine is locked out there, not this one alone.
  const all = rules.problemOf(e(429, { reason: 'locked', retryAfter: 3600, until, all: true }), 'garage', NOW);
  assert.equal(all.all, true);
  assert.match(all.text, /^Too many wrong passwords from all machines\. Try again at \d\d:\d\d\.$/);
  assert.equal(rules.lockedNote('garage', 'Mac', true), 'No machine can view garage until then. Only time lifts the lock.');
  assert.equal(rules.problemOf(e(409, { reason: 'off' }), 'garage', NOW).kind, 'off');
  assert.equal(rules.problemOf(e(409, { reason: 'old' }), 'garage', NOW).kind, 'old');
  assert.equal(rules.problemOf(e(503, { reason: 'away' }), 'garage', NOW).kind, 'away');
  assert.deepEqual(rules.problemOf(e(502, { reason: 'refused', error: 'garage: no' }), 'garage', NOW), { kind: 'error', text: 'garage: no' });
});

test('what a view that ended says, how long one has left, and a new password\'s rules', () => {
  assert.equal(rules.endedText('garage', 'ran out'), 'The view of garage ran out. Pick garage again and enter its password.');
  assert.equal(rules.endedText('garage', 'idle'), rules.endedText('garage', 'ran out'));
  assert.equal(rules.endedText('garage', 'ended by the owner'), 'garage ended the view.');
  assert.equal(rules.endedText('garage', 'password changed'), 'garage\'s password changed. The view ended.');
  assert.match(rules.endedText('garage', 'machine removed'), /no longer in this workspace/);
  assert.equal(rules.endedText('garage', 'scope lowered'), 'This machine may no longer view garage. The view ended.');
  assert.match(rules.endedText('garage', ''), /^The view of garage ended\./);
  assert.match(rules.endedText('garage', 'something new'), /^The view of garage ended\./);
  assert.equal(rules.minutesLeft(new Date(NOW + 14 * 60e3 - 5e3).toISOString(), NOW), '14 min left');
  assert.equal(rules.minutesLeft(new Date(NOW - 5e3).toISOString(), NOW), '1 min left');
  assert.equal(rules.minutesLeft('', NOW), '');
  assert.equal(rules.passwordProblem('short', 'short'), 'At least 12 characters.');
  assert.equal(rules.passwordProblem('a'.repeat(257), 'a'.repeat(257)), 'At most 256 characters.');
  assert.equal(rules.passwordProblem(PASSWORD, `${PASSWORD}!`), 'The two don\'t match.');
  assert.equal(rules.passwordProblem(PASSWORD, PASSWORD), '');
  const rows = rules.viewersOf({ views: [{ viewer: 'garage', opened: new Date(NOW).toISOString() }], locked: [{ viewer: 'studio', until: new Date(NOW + 9e5).toISOString() }] }, 'Mac');
  assert.deepEqual(rows.map((r) => r.kind), ['viewing', 'locked']);
  assert.equal(rows[0].title, 'garage is viewing this Mac');
  assert.match(rows[1].title, /^studio is locked out until \d\d:\d\d$/);
  assert.match(rows[1].sub, /Only time lifts the lock\./);
  assert.deepEqual(rules.viewersOf(null), []);
  // Locked for every machine, or a count that can't be read: said first.
  const every = rules.viewersOf({ views: [], locked: [], all: { lockedUntil: new Date(NOW + 36e5).toISOString(), wrong: 20 } }, 'Mac', NOW);
  assert.equal(every[0].kind, 'all');
  assert.match(every[0].title, /^Viewing is locked for every machine until \d\d:\d\d$/);
  assert.equal(every[0].sub, 'Wrong passwords: 20 in the last hour. Only time lifts the lock.');
  assert.deepEqual(rules.viewersOf({ all: { lockedUntil: new Date(NOW - 1).toISOString(), wrong: 3 } }, 'Mac', NOW), [], 'a lock that ran out');
  assert.deepEqual(rules.viewersOf({ all: { wrong: 3 } }, 'Mac', NOW), []);
  const broken = rules.viewersOf({ all: { unreadable: 'view-attempts.json is not what this version wrote' } }, 'Mac', NOW);
  assert.equal(broken[0].title, 'No machine can view this one');
  assert.match(broken[0].sub, /can't be read: view-attempts\.json/);
  // What the card's fields need before they are sent.
  assert.equal(rules.passwordFormProblem('set', { first: PASSWORD, again: PASSWORD }), '');
  assert.equal(rules.passwordFormProblem('change', { first: PASSWORD, again: PASSWORD }), 'Enter the current password.');
  assert.equal(rules.passwordFormProblem('change', { current: 'x', first: 'short', again: 'short' }), 'At least 12 characters.');
  assert.equal(rules.passwordFormProblem('off', {}), 'Enter the current password.');
  assert.equal(rules.passwordFormProblem('off', { current: 'x' }), '');
  assert.equal(rules.passwordFormProblem('reset', { first: PASSWORD, again: `${PASSWORD}!` }), 'The two don\'t match.');
  assert.equal(rules.marksText({ set: true }), '');
  assert.equal(rules.marksText(null), '');
  assert.equal(rules.marksText({ set: true, reset: '2026-12-27T09:00:00Z', resetBy: 'web' }), 'It was reset without the old one on 27 Dec (web).');
  assert.equal(rules.marksText({ set: true, first: '2026-12-27T09:00:00Z', firstBy: 'local' }), 'A first password turned viewing on on 27 Dec (local).');
  // Both, and with viewing off again since: the marks don't depend on "set".
  assert.equal(rules.marksText({ set: false, first: '2026-12-26T09:00:00Z', reset: '2026-12-27T09:00:00Z' }), 'A first password turned viewing on on 26 Dec. It was reset without the old one on 27 Dec.');
  // The day's count is said next to the hour's.
  assert.equal(rules.viewersOf({ all: { lockedUntil: new Date(NOW + 36e5).toISOString(), wrong: 2, wrongDay: 50 } }, 'Mac', NOW)[0].sub, 'Wrong passwords: 2 in the last hour, 50 in the last day. Only time lifts the lock.');
  assert.equal(rules.viewersOf({ all: { lockedUntil: new Date(NOW + 36e5).toISOString(), wrong: 0, wrongDay: 50 } }, 'Mac', NOW)[0].sub, 'Wrong passwords: 50 in the last day. Only time lifts the lock.');
  assert.equal(rules.viewersOf({ all: { lockedUntil: new Date(NOW + 36e5).toISOString() } }, 'Mac', NOW)[0].sub, 'Only time lifts the lock.');
});

// ---- the data layer

test('while a view is open the reads come from the other machine, and nothing can be changed', async () => {
  requests.length = 0;
  answer = () => ({ status: 200, body: {} });
  queries.setView('garage');
  client.setViewOnly(true);
  try {
    await queries.read('state');
    await queries.read('settings');
    await queries.read('machines');
    await queries.deckMap();
    assert.deepEqual(requests.map((r) => `${r.method} ${r.url}`), [
      'GET /admin/v1/machines/garage/view/state', 'GET /admin/v1/machines/garage/view/settings',
      'GET /admin/v1/machines', 'GET /admin/v1/machines/garage/view/map',
    ]);
    // What a view can't read is never asked of either machine.
    requests.length = 0;
    assert.deepEqual(await queries.read('live'), { sessions: [] });
    assert.deepEqual(await queries.agentQueue('k3f9a2'), { queue: [] });
    for (const what of ['diag', 'telegram', 'bt', 'btBoards']) await assert.rejects(queries.read(what), (e) => e.status === queries.NOT_IN_VIEW);
    await assert.rejects(queries.job('j1'), (e) => e.status === queries.NOT_IN_VIEW);
    assert.equal(requests.length, 0);
    // Every command is refused before it is sent: but leaving the view.
    await assert.rejects(commands.restart(), (e) => e.status === client.VIEW_ONLY);
    await assert.rejects(commands.viewPasswordClear(PASSWORD), (e) => e.status === client.VIEW_ONLY);
    await assert.rejects(commands.viewPasswordReset(PASSWORD), (e) => e.status === client.VIEW_ONLY);
    await assert.rejects(commands.viewsEnd('garage'), (e) => e.status === client.VIEW_ONLY);
    await assert.rejects(client.upload('/admin/v1/ports/x/firmware-file', { name: 'f.bin' }), (e) => e.status === client.VIEW_ONLY);
    await assert.rejects(client.api('POST', '/admin/v1/machines/garage/view/../../restart', {}), (e) => e.status === client.VIEW_ONLY);
    assert.equal(requests.length, 0);
    // A ticket for the page's own event streams is not a change: it is let through.
    await client.api('POST', '/session/ticket');
    assert.deepEqual(requests.map((r) => `${r.method} ${r.url}`), ['POST /session/ticket']);
    for (const near of ['/session', '/session/ticket/x', '/admin/v1/session/ticket', '/session/ticket?x=1']) await assert.rejects(client.api('POST', near, {}), (e) => e.status === client.VIEW_ONLY, near);
    requests.length = 0;
    await commands.viewLeave('garage');
    assert.deepEqual(requests.map((r) => `${r.method} ${r.url}`), ['POST /admin/v1/machines/garage/view/leave']);
    // A machine's name is one path segment.
    requests.length = 0;
    queries.setView('a/b?c');
    await queries.read('state');
    assert.equal(requests[0].url, '/admin/v1/machines/a%2Fb%3Fc/view/state');
  } finally {
    queries.setView('');
    client.setViewOnly(false);
  }
  requests.length = 0;
  await queries.read('state');
  assert.equal(requests[0].url, '/v1/state');
  // The view password's calls: the current one goes along once one is set.
  requests.length = 0;
  await commands.viewPasswordSet(PASSWORD);
  await commands.viewPasswordSet(PASSWORD, 'the one before it');
  await commands.viewPasswordClear('the one before it');
  await commands.viewPasswordReset(PASSWORD);
  assert.deepEqual(requests.map((r) => `${r.url} ${r.body}`), [
    `/admin/v1/machines/view-password {"password":"${PASSWORD}"}`,
    `/admin/v1/machines/view-password {"password":"${PASSWORD}","current":"the one before it"}`,
    '/admin/v1/machines/view-password/clear {"current":"the one before it"}',
    `/admin/v1/machines/view-password/reset {"password":"${PASSWORD}"}`,
  ]);
});

// ---- the components

const switcher = (over = {}) => ViewSwitcher({
  rows: rules.rowsOf(machines(), [], { locks: { shed: NOW + 900e3 }, here: 'Mac', platform: 'macOS', now: NOW }),
  open: true, foot: rules.SWITCHER_FOOT, offHint: rules.offHint, offCommand: rules.OFF_COMMAND, onToggle() {}, onPick() {}, ...over,
});

test('ViewSwitcher: the row states', () => {
  let picked = null;
  const sw = switcher({ onPick: (r) => { picked = r.name; } });
  const opt = (name) => byKey(sw.menu, `view:${name}`);
  assert.equal(opt('attic').attrs['aria-selected'], 'true');
  assert.match(text(opt('attic')), /attic · this Mac macOS/);
  assert.equal(byClass(opt('attic'), 'ck').length, 1, 'the machine on screen has the tick');
  assert.equal(byClass(opt('garage'), 'vlock').length, 1, 'a machine that can be viewed has the lock');
  assert.equal(opt('garage').disabled, false);
  for (const [name, tag] of [['studio', 'out of reach'], ['cellar', 'viewing off'], ['porch', 'needs an update']]) {
    assert.equal(opt(name).disabled, true, name);
    assert.equal(text(byClass(opt(name), 'vst')[0]), tag);
    assert.equal(byClass(opt(name), 'vlock').length, 0);
  }
  assert.match(text(byClass(opt('shed'), 'vst')[0]), /^locked until/);
  assert.ok(byClass(opt('shed'), 'vst')[0].classList.contains('bad'));
  // Viewing off says how to turn it on, once, under that row.
  const hints = byClass(sw.menu, 'vhint');
  assert.equal(hints.length, 1);
  assert.match(text(hints[0]), /Viewing is off on cellar\..*agentctl machines view-password set/);
  assert.match(text(sw.menu), /asks for that machine's view password every time\. Read-only\./);
  opt('garage').on.click({ stopPropagation() {} });
  assert.equal(picked, 'garage');
  // Closed: the button only, with the machine on screen.
  const closed = switcher({ open: false });
  assert.equal(closed.menu, null);
  assert.equal(closed.pick.attrs['aria-expanded'], 'false');
  assert.match(text(closed.el), /Viewing attic this Mac/);
});

test('ViewPrompt: the prompt, a wrong password, locked out, and busy', () => {
  const m = { name: 'garage', color: 2 };
  let sent = null, cancelled = 0;
  const p = ViewPrompt({ machine: m, fingerprint: 'sha256:8D31 6A0C F4B2 97E5', here: 'Mac', onOpen: (pw) => { sent = pw; }, onCancel: () => { cancelled++; } });
  assert.match(text(p.el), /View garage.*sha256:8D31 6A0C F4B2 97E5.*garage's view password.*Asked every time\. It is not kept on this Mac\./);
  const input = byKey(p.el, 'vpw');
  assert.equal(input.attrs.type, 'password');
  assert.equal(input.attrs.autocomplete, 'off');
  // Nothing typed, nothing sent.
  byKey(p.el, 'view-open').on.click({});
  assert.equal(sent, null);
  input.value = PASSWORD;
  byKey(p.el, 'view-open').on.click({});
  assert.equal(sent, PASSWORD);
  assert.equal(input.value, '', 'the field is emptied when it is read');
  byKey(p.el, 'view-cancel').on.click({});
  assert.equal(cancelled, 1);
  // Enter sends too.
  sent = null; input.value = PASSWORD;
  input.on.keydown({ key: 'Enter', preventDefault() {} });
  assert.equal(sent, PASSWORD);

  const wrong = ViewPrompt({ machine: m, problem: { kind: 'wrong', text: 'Wrong password. 2 tries left.' }, onOpen() {}, onCancel() {} });
  assert.equal(text(byClass(wrong.el, 'verr')[0]), 'Wrong password. 2 tries left.');
  assert.equal(byClass(wrong.el, 'verr')[0].attrs.role, 'alert');
  assert.ok(byKey(wrong.el, 'vpw').classList.contains('bad'));
  assert.equal(byKey(wrong.el, 'vpw').value, '');

  const locked = ViewPrompt({ machine: m, problem: { kind: 'locked', text: 'Too many wrong passwords. Try again at 10:32.' }, lockedNote: rules.lockedNote('garage', 'Mac'), onOpen() {}, onCancel() {} });
  assert.equal(byKey(locked.el, 'vpw'), undefined, 'locked out: no field');
  assert.equal(byKey(locked.el, 'view-open'), undefined);
  assert.equal(text(byKey(locked.el, 'view-cancel')), 'Close');
  assert.match(text(locked.el), /Try again at 10:32\..*Only this Mac is locked out of garage\. Only time lifts the lock\./);

  const busy = ViewPrompt({ machine: m, busy: true, onOpen: () => { sent = 'again'; }, onCancel() {} });
  assert.equal(byKey(busy.el, 'view-open').disabled, true);
  assert.equal(byKey(busy.el, 'view-cancel').disabled, true);
  // The two buttons are one size: the same class sets it.
  for (const k of ['view-open', 'view-cancel']) assert.ok(byKey(p.el, k).classList.contains('vb'));
});

test('ViewBanner: viewing, out of reach, and being viewed', () => {
  const m = { name: 'garage', color: 2 };
  let left = 0, ended = null;
  const v = ViewBanner({ kind: 'viewing', machine: m, left: '14 min left', onLeave: () => { left++; } });
  assert.equal(text(v.el), 'Viewing garage · read-only · 14 min left · Controls are off here. Leave the view to act. Leave view');
  byKey(v.el, 'view-leave').on.click({});
  assert.equal(left, 1);
  assert.ok(v.el.styles['--mc'], 'the banner takes the machine\'s colour');
  const a = ViewBanner({ kind: 'away', machine: m, left: '9 min left', since: '10:07', word: 'out of reach', onLeave() {} });
  assert.equal(text(a.el), 'garage is out of reach since 10:07 · Showing what was read last. The view ends in 9 min. Leave view');
  assert.ok(a.el.classList.contains('grey'));
  const w = ViewBanner({ kind: 'viewed', machine: { name: 'attic', color: 1 }, since: '10:02', here: 'machine', onEnd: (b) => { ended = b; } });
  assert.equal(text(w.el), 'attic is viewing this machine, since 10:02 · read-only End');
  const end = byKey(w.el, 'view-end:attic');
  end.on.click({ currentTarget: end });
  assert.equal(ended, end);
});

const card = (over = {}) => ViewPasswordCard({
  status: { set: false }, viewers: [], colorOf: () => 2, awayOf: () => false, here: 'Mac', check: rules.passwordFormProblem,
  onForm() {}, onSet() {}, onReset() {}, onOff() {}, onEnd() {}, ...over,
});
const OLD = 'the password before this one';

test('ViewPasswordCard: off, and the first password', () => {
  assert.equal(card({ status: null }).el, null, 'a machine that keeps no view password has no card');
  let form = null;
  const off = card({ onForm: (f) => { form = f; } });
  assert.match(text(off.el), /Let other machines view this one always behind a password Viewing is off No other machine can view this one\./);
  byKey(off.el, 'vp-set').on.click({});
  assert.equal(form, 'set');

  let set = null;
  const turning = card({ form: 'set', onSet: (pw, b, current) => { set = { pw, current }; }, onForm: (f) => { form = f; } });
  assert.match(text(turning.el), /View password Once more At least 12 characters\. It is never shown again\. Use a different one on each machine\. Cancel Turn on/);
  assert.equal(byKey(turning.el, 'vp0'), undefined, 'no current password to ask for');
  assert.equal(byKey(turning.el, 'vp-forgot'), undefined);
  const [one, two] = [byKey(turning.el, 'vp1'), byKey(turning.el, 'vp2')];
  for (const f of [one, two]) { assert.equal(f.attrs.type, 'password'); assert.equal(f.attrs.autocomplete, 'new-password'); }
  const on = byKey(turning.el, 'vp-on');
  one.value = 'short'; two.value = 'short';
  on.on.click({ currentTarget: on });
  assert.equal(set, null);
  assert.match(text(turning.el), /At least 12 characters\./);
  one.value = PASSWORD; two.value = `${PASSWORD}?`;
  on.on.click({ currentTarget: on });
  assert.equal(set, null);
  assert.match(text(turning.el), /The two don't match\./);
  two.value = PASSWORD;
  on.on.click({ currentTarget: on });
  assert.deepEqual(set, { pw: PASSWORD, current: '' });
  assert.equal(one.value + two.value, '', 'both fields are emptied when they are read');
  byKey(turning.el, 'vp-cancel').on.click({});
  assert.equal(form, '');
  // What the service refused is said under the fields.
  assert.match(text(card({ form: 'set', problem: 'the password is too short' }).el), /the password is too short/);
});

test('ViewPasswordCard: on; changing and turning off ask for the current password; a forgotten one is reset', () => {
  let form = null;
  const isOn = card({ status: { set: true, since: '2026-12-12T09:00:00Z' }, onForm: (f) => { form = f; } });
  assert.match(text(isOn.el), /Viewing is on On since 12 Dec\. Other machines enter this password every time and see this Mac read-only\. Change password Turn off/);
  byKey(isOn.el, 'vp-change').on.click({});
  assert.equal(form, 'change');
  byKey(isOn.el, 'vp-off').on.click({});
  assert.equal(form, 'off', 'Turn off asks for the current password first');
  // For a day after a reset the card says so.
  assert.match(text(card({ status: { set: true, since: '2026-12-27T09:00:00Z', reset: '2026-12-27T09:00:00Z', resetBy: 'web' } }).el), /On since 27 Dec\. It was reset without the old one on 27 Dec \(web\)\. Other machines/);

  // A first password is said for a day too, and both marks stay when viewing is off again.
  assert.match(text(card({ status: { set: true, since: '2026-12-27T09:00:00Z', first: '2026-12-27T09:00:00Z', firstBy: 'local' } }).el), /On since 27 Dec\. A first password turned viewing on on 27 Dec \(local\)\. Other machines/);
  assert.match(text(card({ status: { set: false, first: '2026-12-26T09:00:00Z', reset: '2026-12-27T09:00:00Z', resetBy: 'web' } }).el), /Viewing is off A first password turned viewing on on 26 Dec\. It was reset without the old one on 27 Dec \(web\)\. No other machine can view this one\./);

  // Change: the current one, then the new one twice.
  let set = null;
  const change = card({ status: { set: true }, form: 'change', onSet: (pw, b, current) => { set = { pw, current }; }, onForm: (f) => { form = f; } });
  assert.match(text(change.el), /Current password New password Once more The new one needs at least 12 characters\. Every open view ends\. Forgot it\? Cancel Change/);
  const [was, one, two, go] = ['vp0', 'vp1', 'vp2', 'vp-on'].map((k) => byKey(change.el, k));
  assert.equal(was.attrs.type, 'password');
  assert.equal(was.attrs.autocomplete, 'current-password');
  one.value = PASSWORD; two.value = PASSWORD;
  go.on.click({ currentTarget: go });
  assert.equal(set, null);
  assert.match(text(change.el), /Enter the current password\./);
  was.value = OLD;
  go.on.click({ currentTarget: go });
  assert.deepEqual(set, { pw: PASSWORD, current: OLD });
  assert.equal(was.value + one.value + two.value, '', 'all three fields are emptied when they are read');
  assert.match(text(card({ status: { set: true }, form: 'change', problem: 'wrong current password' }).el), /wrong current password/);
  byKey(change.el, 'vp-forgot').on.click({});
  assert.equal(form, 'reset');

  // Reset: no current one, and it says what it costs.
  let reset = null;
  const forgot = card({ status: { set: true }, form: 'reset', onReset: (pw) => { reset = pw; }, onSet: () => { reset = 'set was called'; } });
  assert.match(text(forgot.el), /New password Once more For a password you forgot\. Every open view ends, locked-out machines stay locked out, and this machine says for a day that the password was reset\. Cancel Reset password/);
  assert.equal(byKey(forgot.el, 'vp0'), undefined);
  byKey(forgot.el, 'vp1').value = PASSWORD; byKey(forgot.el, 'vp2').value = PASSWORD;
  const rgo = byKey(forgot.el, 'vp-on');
  rgo.on.click({ currentTarget: rgo });
  assert.equal(reset, PASSWORD);

  // Turn off: the current one only.
  let cleared = null;
  const turnOff = card({ status: { set: true }, form: 'off', onOff: (current) => { cleared = current; } });
  assert.match(text(turnOff.el), /Current password Enter the current password to turn viewing off\. Every open view ends\. Cancel Turn off/);
  assert.equal(byKey(turnOff.el, 'vp1'), undefined);
  const ogo = byKey(turnOff.el, 'vp-on');
  ogo.on.click({ currentTarget: ogo });
  assert.equal(cleared, null, 'nothing typed, nothing sent');
  byKey(turnOff.el, 'vp0').value = OLD;
  byKey(turnOff.el, 'vp0').on.keydown({ key: 'Enter', preventDefault() {} });
  assert.equal(cleared, OLD);
  assert.equal(byKey(turnOff.el, 'vp0').value, '');
  // In every form the buttons are in one fixed-size row.
  for (const c of [change, forgot, turnOff]) for (const r of byClass(c.el, 'row')) assert.ok(r.classList.contains('fixr'));
});

test('ViewPasswordCard: who views, who is locked out, and viewing locked for every machine', () => {
  let ended = null;
  const viewers = rules.viewersOf({
    views: [{ viewer: 'garage', opened: new Date(NOW).toISOString() }], locked: [{ viewer: 'studio', until: new Date(NOW + 9e5).toISOString() }],
    all: { lockedUntil: new Date(NOW + 36e5).toISOString(), wrong: 20 },
  }, 'Mac', NOW);
  const isOn = card({ status: { set: true }, viewers, onEnd: (name) => { ended = name; } });
  assert.match(text(isOn.el), /Viewing is locked for every machine until \d\d:\d\d Wrong passwords: 20 in the last hour\. Only time lifts the lock\. Locked/);
  assert.match(text(isOn.el), /garage is viewing this Mac since \d\d:\d\d · read-only · it ends by itself after 15 min without use End/);
  assert.match(text(isOn.el), /studio is locked out until \d\d:\d\d Wrong passwords from studio\. Only time lifts the lock\. Locked out/);
  const endBtn = byKey(isOn.el, 'vp-end:garage');
  endBtn.on.click({ currentTarget: endBtn });
  assert.equal(ended, 'garage');
  for (const r of byClass(isOn.el, 'row')) assert.ok(r.classList.contains('fixr'));
  // The rows are not shown over the fields.
  assert.doesNotMatch(text(card({ status: { set: true }, viewers, form: 'change' }).el), /is viewing this Mac/);
  // While another machine's deck is on screen nothing here can be pressed.
  const ro = card({ status: { set: true }, viewers, readOnly: true });
  for (const k of ['vp-change', 'vp-off', 'vp-end:garage']) assert.equal(byKey(ro.el, k).disabled, true, k);
});

test('names and words from another machine go in as text, never as markup', () => {
  const ms = machines();
  ms.machines[0] = { ...ms.machines[0], name: EVIL, version: EVIL };
  ms.machines[3] = { ...ms.machines[3], name: `${EVIL}2`, version: EVIL };
  ms.words.away = EVIL;
  const rows = rules.rowsOf(ms, [], { now: NOW });
  const parts = [
    ViewSwitcher({ rows, open: true, foot: rules.SWITCHER_FOOT, offHint: rules.offHint, offCommand: rules.OFF_COMMAND, onToggle() {}, onPick() {} }).menu,
    ViewPrompt({ machine: { name: EVIL, color: 2 }, fingerprint: EVIL, problem: rules.problemOf({ status: 502, message: EVIL, data: { reason: 'refused' } }, EVIL, NOW), onOpen() {}, onCancel() {} }).el,
    ViewPrompt({ machine: { name: EVIL, color: 2 }, problem: { kind: 'locked', text: EVIL }, lockedNote: rules.lockedNote(EVIL), onOpen() {}, onCancel() {} }).el,
    ViewBanner({ kind: 'viewing', machine: { name: EVIL, color: 2 }, left: EVIL, onLeave() {} }).el,
    ViewBanner({ kind: 'away', machine: { name: EVIL, color: 2 }, word: EVIL, since: EVIL, onLeave() {} }).el,
    ViewBanner({ kind: 'viewed', machine: { name: EVIL, color: 2 }, since: EVIL, onEnd() {} }).el,
    card({ status: { set: true, since: EVIL, reset: '2026-12-27T09:00:00Z', resetBy: EVIL, first: '2026-12-27T09:00:00Z', firstBy: EVIL }, viewers: rules.viewersOf({ views: [{ viewer: EVIL, opened: EVIL }], locked: [{ viewer: EVIL, until: EVIL }], all: { unreadable: EVIL } }) }).el,
    card({ status: { set: true }, form: 'change', problem: EVIL }).el,
  ];
  for (const el of parts) {
    assert.ok(text(el).includes(EVIL), 'the name is shown as it is');
    for (const t of tags(el)) assert.ok(!['IMG', 'SCRIPT', 'IFRAME'].includes(t), `made a ${t}`);
    for (const x of all(el)) {
      for (const [k, v] of Object.entries(x.attrs)) {
        if (String(v).includes('<img')) assert.ok(['data-k', 'data-machine', 'title'].includes(k), `the name is in ${k}`);
      }
      assert.ok(!Object.keys(x.on).some((k) => k.startsWith('error')));
    }
  }
  assert.equal(rules.endedText(EVIL, EVIL).includes(EVIL), true);
});

// ---- the page's part (pages/viewing.js)

function page(ms = machines()) {
  const S = { machines: ms, views: null, state: { agents: [{ id: 'a' }] }, system: { platform: 'darwin/arm64', version: '0.9.0' }, errors: {} };
  const side = new El('aside'), main = new El('main'), dialog = new El('div'), menu = new El('div');
  const shown = { switcher: null, view: null };
  const toasts = [];
  let reloads = 0;
  const v = Viewing({
    store: S, dialog, menu,
    sidebar: { el: side, update: (p) => { if ('switcher' in p) { shown.switcher = p.switcher; side.children = p.switcher ? [p.switcher] : []; } } },
    frame: { el: main, update: (p) => { if ('view' in p) { shown.view = p.view; main.children = p.view.banners; } } },
    toast: (m, bad) => toasts.push(m), busy: async (b, fn) => fn(),
    reload: async () => { reloads++; S.system = { platform: 'linux/amd64', version: '0.9.0' }; S.state = { agents: [] }; },
    loadViews: async () => {}, now: () => NOW,
  });
  return { S, v, side, main, dialog, menu, shown, toasts, reloads: () => reloads, tree: () => [side, main, dialog, menu] };
}

test('a view password is in one request\'s body and nowhere else', async () => {
  kept.length = 0; requests.length = 0;
  const p = page();
  p.v.draw();
  // Wrong first, then right.
  let tries = 0;
  answer = (url, method) => {
    if (method === 'POST' && url === '/admin/v1/machines/garage/view') {
      tries++;
      return tries === 1 ? { status: 403, body: { error: 'wrong password', reason: 'wrong', left: 4 } }
        : { status: 200, body: { machine: 'garage', idle: 900, expires: new Date(NOW + 14 * 60e3).toISOString() } };
    }
    return { status: 200, body: {} };
  };
  byKey(p.side, 'view-pick').on.click({ stopPropagation() {} });
  byKey(p.menu, 'view:garage').on.click({ stopPropagation() {} });
  assert.match(text(p.dialog), /View garage/);
  for (const attempt of ['not the password at all', PASSWORD]) {
    byKey(p.dialog, 'vpw').value = attempt;
    byKey(p.dialog, 'view-open').on.click({});
    await tick();
    if (attempt !== PASSWORD) assert.match(text(p.dialog), /Wrong password\. 4 tries left\./);
  }
  assert.equal(p.v.on(), true);
  assert.equal(p.v.name(), 'garage');
  assert.equal(p.dialog.hidden, true);

  const sends = requests.filter((r) => r.method === 'POST' && r.url.endsWith('/view'));
  assert.equal(sends.length, 2);
  assert.deepEqual(JSON.parse(sends[1].body), { password: PASSWORD });
  for (const secret of [PASSWORD, 'not the password at all']) {
    for (const r of requests) assert.ok(!r.url.includes(secret) && !decodeURIComponent(r.url).includes(secret), `in an address: ${r.url}`);
    assert.equal(requests.filter((r) => r.body.includes(secret)).length, 1, 'in one request\'s body');
    assert.deepEqual(kept.filter((k) => k.includes(secret)), [], 'in storage, the address or a log');
    for (const root of p.tree()) {
      for (const x of all(root)) {
        assert.ok(!String(x.textContent).includes(secret) && !String(x.value).includes(secret), 'on the page');
        for (const v of Object.values(x.attrs)) assert.ok(!String(v).includes(secret), 'in an attribute');
      }
    }
    assert.ok(!JSON.stringify(p.S).includes(secret), 'in the page\'s state');
    assert.ok(!location.href.includes(secret) && !location.hash.includes(secret));
  }
  assert.deepEqual(kept, [], 'nothing was stored or logged at all');
  client.setViewOnly(false); queries.setView('');
});

test('opening, the banner, the lock, and how a view ends', async () => {
  const p = page();
  p.v.draw();
  assert.match(text(p.side), /Viewing attic this Mac/);
  assert.equal(p.shown.view.readOnly, false);
  assert.deepEqual(p.shown.view.banners, []);

  // Locked out: the prompt says until when, and the row stays locked.
  answer = () => ({ status: 429, body: { error: 'locked', reason: 'locked', retryAfter: 900, until: new Date(NOW + 900e3).toISOString() } });
  p.v.pick({ kind: 'open', name: 'garage' });
  byKey(p.dialog, 'vpw').value = 'not the password at all';
  byKey(p.dialog, 'view-open').on.click({});
  await tick();
  assert.match(text(p.dialog), /Too many wrong passwords\. Try again at \d\d:\d\d\..*Only this Mac is locked out of garage\. Only time lifts the lock\./);
  assert.equal(byKey(p.dialog, 'vpw'), undefined);
  byKey(p.dialog, 'view-cancel').on.click({});
  assert.equal(p.dialog.hidden, true);
  byKey(p.side, 'view-pick').on.click({ stopPropagation() {} });
  assert.match(text(byKey(p.menu, 'view:garage')), /locked until/);
  assert.equal(byKey(p.menu, 'view:garage').disabled, true);
  assert.equal(p.v.on(), false);
  // A row that can't be viewed asks for nothing.
  p.v.pick({ kind: 'off', name: 'cellar', disabled: true });
  assert.equal(p.dialog.hidden, true);

  // Another machine opens.
  answer = () => ({ status: 200, body: { machine: 'shed', idle: 900, expires: new Date(NOW + 14 * 60e3 - 1).toISOString() } });
  p.v.pick({ kind: 'open', name: 'shed' });
  byKey(p.dialog, 'vpw').value = PASSWORD;
  byKey(p.dialog, 'view-open').on.click({});
  await tick();
  assert.equal(p.v.name(), 'shed');
  assert.equal(p.reloads(), 1);
  assert.equal(p.shown.view.readOnly, true);
  assert.equal(text(p.main), 'Viewing shed · read-only · 14 min left · Controls are off here. Leave the view to act. Leave view');
  assert.match(text(p.side), /Viewing shed Linux/);
  assert.equal(queries.viewOf(), 'shed');
  assert.equal(p.S.viewing, 'shed');
  await assert.rejects(commands.restart(), (e) => e.status === client.VIEW_ONLY);

  // It goes out of reach: what was read stays, grey.
  p.S.machines.machines[4] = { ...p.S.machines.machines[4], reachable: false, awaySince: new Date(NOW - 60e3).toISOString() };
  assert.equal(p.v.readFailed({ status: 503, data: { reason: 'away' } }), true);
  p.v.tick();
  assert.match(text(p.main), /^shed is out of reach since \d\d:\d\d · Showing what was read last\. The view ends in 14 min\. Leave view$/);
  assert.equal(p.shown.view.stale, true);
  assert.equal(p.v.on(), true);

  // Any other failed read is the page's to show.
  assert.equal(p.v.readFailed({ status: 502, data: {} }), false);

  // The other machine ended it: back here, with why, and commands work again.
  requests.length = 0;
  assert.equal(p.v.readFailed({ status: 410, data: { reason: 'ended', why: 'ended by the owner' } }), true);
  await tick();
  assert.equal(p.v.on(), false);
  assert.deepEqual(p.toasts, ['shed ended the view.']);
  assert.equal(p.S.viewing, '');
  assert.equal(queries.viewOf(), '');
  assert.equal(p.shown.view.readOnly, false);
  assert.equal(p.reloads(), 2);
  await commands.restart();
  // Outside a view a 410 is not the view's.
  assert.equal(p.v.readFailed({ status: 410, data: {} }), false);

  // Leave view tells the other machine and comes back without a toast.
  p.S.machines.machines[4].reachable = true;
  p.v.pick({ kind: 'open', name: 'shed' });
  byKey(p.dialog, 'vpw').value = PASSWORD;
  byKey(p.dialog, 'view-open').on.click({});
  await tick();
  requests.length = 0;
  byKey(p.main, 'view-leave').on.click({});
  await tick();
  assert.equal(p.v.on(), false);
  assert.ok(requests.some((r) => r.method === 'POST' && r.url === '/admin/v1/machines/shed/view/leave'));
  assert.equal(p.toasts.length, 1);
  assert.equal(queries.viewOf(), '');
});

test('a view the service still holds when the page loads is left; another machine viewing this one shows with End', async () => {
  const ms = machines();
  ms.machines[0].viewing = { machine: 'garage', idle: 900, expires: new Date(NOW + 6e5).toISOString() };
  const p = page(ms);
  requests.length = 0;
  answer = () => ({ status: 200, body: { left: true, ended: 1 } });
  await p.v.start();
  await tick();
  assert.deepEqual(requests.map((r) => `${r.method} ${r.url}`), ['POST /admin/v1/machines/garage/view/leave']);
  assert.equal(p.v.on(), false);

  p.S.views = { views: [{ viewer: 'garage', opened: new Date(NOW).toISOString() }], locked: [] };
  p.v.draw();
  assert.match(text(p.main), /^garage is viewing this Mac, since \d\d:\d\d · read-only End$/);
  requests.length = 0;
  const end = byKey(p.main, 'view-end:garage');
  end.on.click({ currentTarget: end });
  await tick();
  assert.deepEqual(requests.map((r) => `${r.method} ${r.url} ${r.body}`), ['POST /admin/v1/machines/views/end {"name":"garage"}']);
  // A deck of one machine has no switcher.
  const alone = page(machines({ machines: [] }));
  alone.v.draw();
  assert.equal(alone.shown.switcher, null);
});

test('PasswordField hands its value over once', () => {
  const f = PasswordField({ id: 'x', label: 'Password' });
  f.input.value = PASSWORD;
  assert.equal(f.take(), PASSWORD);
  assert.equal(f.take(), '');
  assert.equal(f.input.attrs.type, 'password');
  assert.equal(f.input.attrs.value, undefined, 'never written as an attribute');
});
