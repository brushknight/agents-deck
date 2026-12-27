// Machines, Invite a machine (pages/MachinesPage.js): a new code cancels
// any made before (here, another tab, agentctl machines invite), so opening
// the page makes none; only Make a code does. When the service can't make
// one (a 500, a name kept for the deck), the page says why and asks again
// only on another press, never on a redraw.
//
// This machine's row offers Join a workspace only while the machine is on
// its own; once it knows another machine it offers Leave instead, which
// asks for a second press.
//
// A small stand-in for the DOM, and fetch answering every invite with an
// error. Plain Node, no packages: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

class El {
  constructor(tag, text = '') {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.on = {}; this.textContent = text; this.className = '';
    this.style = { setProperty() {} }; this.classList = { toggle() {}, add() {}, remove() {}, contains() { return false; } }; this.isConnected = true;
  }
  setAttribute(k, v) { this.attrs[k] = v; } getAttribute(k) { return this.attrs[k] ?? null; } removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(k, fn) { this.on[k] = fn; } append(...c) { this.children.push(...c); } prepend(...c) { this.children.unshift(...c); }
  replaceChildren(...c) { this.children = c; } replaceWith() {} remove() {} contains() { return false; }
  querySelector() { return null; } querySelectorAll() { return []; } focus() {} get firstChild() { return this.children[0]; }
}
globalThis.Node = El;
globalThis.document = { createElement: (t) => new El(t), createElementNS: (_, t) => new El(t), createTextNode: (s) => new El('#text', s), createDocumentFragment: () => new El('frag'), activeElement: null };
globalThis.CSS = { escape: (s) => s };

let posts = 0, leaves = 0;
globalThis.fetch = async (url, o) => {
  if (String(url).includes('/machines/invite') && o?.method === 'POST') posts++;
  if (String(url).includes('/machines/leave') && o?.method === 'POST') leaves++;
  return new Response(JSON.stringify({ error: 'this machine is called "web", a name kept for the deck itself' }), { status: 500, headers: { 'Content-Type': 'application/json' } });
};

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { MachinesPage } = await import(new URL('pages/MachinesPage.js', statics).href);

const texts = (el) => [el.textContent, ...el.children.flatMap((c) => texts(c))].join(' ');
const find = (el, fn) => (fn(el) ? el : el.children.map((c) => find(c, fn)).find(Boolean));
const tick = (ms) => new Promise((r) => setTimeout(r, ms));

test('Invite a machine: opening the page makes no code; a press makes one, and a failure isn\'t retried', async () => {
  const el = new El('div');
  const page = MachinesPage({ el });
  const props = {
    arg: 'invite', machines: { enabled: true, name: 'studio', color: 1, machines: [], words: { away: 'out of reach' } }, settings: {}, system: {}, agents: [],
    busy: async (b, fn) => fn(), toast: () => {}, copy: () => {}, patch: () => {}, reload: async () => {}, go: () => {},
    redraw: (force) => page.update({ ...props, force }),
  };
  page.update(props);
  await tick(50);
  page.leave();
  page.update({ ...props, arg: '' });
  page.update({ ...props, force: true });
  await tick(50);
  assert.equal(posts, 0, 'opening the page twice made a code');
  assert.match(texts(el), /Make a code/);

  const make = () => find(el, (x) => x.tagName === 'BUTTON' && x.attrs['data-k'] === 'mn-new');
  make().on.click({ currentTarget: make() });
  await tick(100);
  assert.equal(posts, 1);
  assert.match(texts(el), /No code made/);
  assert.match(texts(el), /kept for the deck itself/);
  page.update({ ...props, force: true });
  await tick(50);
  assert.equal(posts, 1, 'a redraw asked again');
  make().on.click({ currentTarget: make() });
  await tick(50);
  assert.equal(posts, 2);
});

test('this machine\'s row: Join a workspace on its own, Leave once in a workspace', async () => {
  const el = new El('div');
  const page = MachinesPage({ el });
  const base = { enabled: true, name: 'studio', color: 1, machines: [], words: { away: 'out of reach' } };
  const props = {
    arg: '', machines: base, settings: {}, system: { platform: 'darwin/arm64' }, agents: [],
    busy: async (b, fn) => fn(), toast: () => {}, copy: () => {}, patch: () => {}, reload: async () => {}, go: () => {},
    redraw: (force) => page.update({ ...props, force }),
  };
  const byKey = (k) => find(el, (x) => x.attrs['data-k'] === k);

  page.update({ ...props, force: true });
  assert.ok(byKey('mn-join-link'), 'on its own: no Join a workspace');
  assert.equal(byKey('mn-leave'), undefined);

  const two = { ...base, machines: [{ name: 'attic', color: 3, reachable: true }] };
  page.update({ ...props, machines: two, force: true });
  assert.equal(byKey('mn-join-link'), undefined, 'in a workspace, it still offers Join a workspace');
  const leave = byKey('mn-leave');
  assert.ok(leave, 'in a workspace: no Leave');
  await leave.on.click();
  assert.equal(leaves, 0, 'one press left');
  await leave.on.click();
  await tick(20);
  assert.equal(leaves, 1);

  // A redraw (every few seconds) keeps the press waiting, and a Leave on
  // its way can't be sent again.
  page.update({ ...props, machines: two, force: true });
  const again = byKey('mn-leave');
  await again.on.click();
  page.update({ ...props, machines: two, force: true });
  assert.equal(byKey('mn-leave'), again, 'a redraw made a fresh Leave, dropping the first press');
  let answer;
  globalThis.fetch = async (url, o) => {
    if (String(url).includes('/machines/leave') && o?.method === 'POST') { leaves++; await new Promise((r) => { answer = r; }); }
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
  };
  const sent = again.on.click();
  await tick(10);
  page.update({ ...props, machines: two, force: true });
  const during = byKey('mn-leave');
  assert.equal(during.disabled, true, 'Leave is pressable while one is on its way');
  assert.match(during.textContent, /Leaving/);
  await during.on.click();
  await during.on.click();
  assert.equal(leaves, 2, 'Leave went more than once');
  answer();
  await sent;
});

test('a machine introduced but not linked yet: Leave, not Join a workspace', () => {
  const el = new El('div');
  const page = MachinesPage({ el });
  const machines = { enabled: true, name: 'studio', color: 1, machines: [], members: [{ name: 'loft', state: 'joining', by: 'attic' }], words: { away: 'out of reach' } };
  const props = { arg: '', machines, settings: {}, system: {}, agents: [], busy: async (b, fn) => fn(), toast: () => {}, copy: () => {}, patch: () => {}, reload: async () => {}, go: () => {}, redraw: () => {} };
  page.update({ ...props, force: true });
  const byKey = (k) => find(el, (x) => x.attrs['data-k'] === k);
  assert.ok(byKey('mn-leave'));
  assert.equal(byKey('mn-join-link'), undefined);
});

test('the notes on a machine\'s CA show under its row, with the command', () => {
  const el = new El('div');
  const page = MachinesPage({ el });
  const machines = { enabled: true, name: 'studio', color: 1, words: { away: 'out of reach' },
    machines: [{ name: 'attic', color: 3, reachable: true, rttMs: 12, disputed: '2026-12-26T10:31:00Z' }],
    members: [{ name: 'loft', state: 'member', returned: [{ by: 'attic', caFingerprint: 'sha256:aa', wasCA: 'sha256:bb', at: '2026-12-26T10:31:00Z' }] }] };
  const props = { arg: '', machines, settings: {}, system: {}, agents: [], busy: async (b, fn) => fn(), toast: () => {}, copy: () => {}, patch: () => {}, reload: async () => {}, go: () => {}, redraw: () => {} };
  page.update({ ...props, force: true });
  const all = texts(el);
  assert.match(all, /attic was offered with two CAs/);
  assert.match(all, /agentctl machines resolve attic --ca <fingerprint>/);
  assert.match(all, /loft came back with another CA, introduced by attic/);
  assert.match(all, /agentctl machines remove loft/);
  assert.match(all, /12 ms/);
  assert.doesNotMatch(all, /under 1 ms/);
});

test('a machine another one removed says who and when on its own row, until it is in a workspace again', () => {
  const el = new El('div');
  const page = MachinesPage({ el });
  const at = new Date(); at.setHours(14, 2, 0, 0);
  const machines = { enabled: true, name: 'garage', color: 2, machines: [], members: [], words: { away: 'out of reach' }, removed: { by: 'attic', at: at.toISOString() } };
  const props = { arg: '', machines, settings: {}, system: {}, agents: [], busy: async (b, fn) => fn(), toast: () => {}, copy: () => {}, patch: () => {}, reload: async () => {}, go: () => {}, redraw: () => {} };
  page.update({ ...props, force: true });
  const note = find(el, (x) => x.attrs['data-k'] === 'mn-removed');
  assert.ok(note, 'no note on this machine\'s row');
  assert.match(texts(note), /Removed from the workspace/);
  assert.match(texts(note), /attic removed this machine at 14:02\. Its agents here keep running\. To come back, ask a machine in the workspace for a new join code\./);
  assert.ok(find(el, (x) => x.attrs['data-k'] === 'mn-join-link'), 'Join a workspace is still offered');

  page.update({ ...props, machines: { ...machines, removed: undefined }, force: true });
  assert.equal(find(el, (x) => x.attrs['data-k'] === 'mn-removed'), undefined, 'a note without a removal');
  page.update({ ...props, machines: { ...machines, machines: [{ name: 'attic', color: 1, reachable: true }] }, force: true });
  assert.equal(find(el, (x) => x.attrs['data-k'] === 'mn-removed'), undefined, 'a note once linked again');
});
