// A read still on its way when the deck on screen changes (a view opened,
// left or ended) belongs to the other machine. Its answer and its error are
// dropped: one machine's agents never land as another's.
// (data/queries.js: the view epoch; pages/shell.js: load.)
//
// A small stand-in for the DOM, and a fetch that answers when the test says.
// Plain Node, no packages: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

class El {
  constructor(tag, text = '') {
    this.tagName = tag.toUpperCase(); this.children = []; this.attrs = {}; this.on = {}; this._text = text; this.className = '';
    this.value = ''; this.disabled = false; this.hidden = false; this.isConnected = true; this.dataset = {};
    this.style = { setProperty() {} };
    const names = () => this.className.split(/\s+/).filter(Boolean);
    this.classList = {
      add: (c) => { if (!names().includes(c)) this.className = [...names(), c].join(' '); },
      remove: (c) => { this.className = names().filter((x) => x !== c).join(' '); },
      toggle: (c, on) => { if (on ?? !names().includes(c)) this.classList.add(c); else this.classList.remove(c); },
      contains: (c) => names().includes(c),
    };
  }
  get textContent() { return this._text; }
  set textContent(v) { this._text = String(v); this.children = []; }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k] ?? null; }
  hasAttribute(k) { return k in this.attrs; }
  removeAttribute(k) { delete this.attrs[k]; }
  addEventListener(k, fn) { this.on[k] = fn; }
  append(...c) { this.children.push(...c); }
  prepend(...c) { this.children.unshift(...c); }
  replaceChildren(...c) { this.children = c; }
  matches() { return false; }
  closest() { return null; }
  contains() { return false; }
  querySelector() { return new El('div'); }
  querySelectorAll() { return []; }
  focus() {}
  scrollTo() {}
  replaceWith() {}
  remove() {}
  before() {}
  after() {}
  insertBefore() {}
}
globalThis.Node = El;
const byId = new Map();
globalThis.document = {
  createElement: (t) => new El(t), createElementNS: (_, t) => new El(t), createTextNode: (s) => new El('#text', s), createDocumentFragment: () => new El('frag'),
  getElementById: (id) => { if (!byId.has(id)) byId.set(id, new El('div')); return byId.get(id); },
  documentElement: new El('html'), body: new El('body'), querySelector: () => new El('div'), querySelectorAll: () => [], addEventListener() {}, activeElement: null, hidden: false, title: '',
};
globalThis.MutationObserver = class { observe() {} disconnect() {} };
globalThis.CSS = { escape: (s) => s };
globalThis.localStorage = { setItem() {}, getItem: () => null, removeItem() {} };
globalThis.location = { hash: '#home', search: '', href: 'http://127.0.0.1/#home' };

// fetch waits until the test lets each answer go.
let pending = [];
globalThis.fetch = (url) => new Promise((resolve) => pending.push({
  url: String(url),
  go: (body, status = 200) => resolve(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })),
}));

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const load = (p) => import(new URL(p, statics).href);
const queries = await load('data/queries.js');
const client = await load('data/client.js');
const { Shell } = await load('pages/shell.js');
const tick = (ms = 10) => new Promise((r) => setTimeout(r, ms));

const enter = (name) => { queries.setView(name); client.setViewOnly(true); };
const leave = () => { queries.setView(''); client.setViewOnly(false); };
const GARAGE = { agents: [{ id: 'g1', title: 'garage agent' }] };
const HERE = { agents: [{ id: 'a1', title: 'attic agent' }] };

function shell() {
  const S = { errors: {}, page: 'home' };
  const failed = [];
  const sh = Shell({ store: S, inApp: false, remember() {}, page: () => 'home', readFailed: (e) => { failed.push(e); return false; }, viewed: () => queries.viewOf() });
  return { S, sh, failed };
}

test('the page: a read of the viewed machine answered after Leave is not kept as this machine\'s', async () => {
  pending = [];
  const { S, sh } = shell();
  enter('garage');
  const p = sh.load('agents');
  await tick();
  assert.equal(pending.length, 1);
  assert.match(pending[0].url, /\/machines\/garage\/view\/agents$/);
  leave(); S.agents = null; // what pages/viewing.js back() does
  pending[0].go(GARAGE);
  assert.equal(await p, null);
  assert.equal(S.agents, null);
  assert.deepEqual(S.errors, {});
  // The read asked after Leave is this machine's, and it is kept.
  const q = sh.load('agents');
  await tick();
  assert.equal(pending[1].url, '/admin/v1/agents');
  pending[1].go(HERE);
  await q;
  assert.deepEqual(S.agents, HERE);
});

test('the page: this machine\'s read answered after a view opened is not kept as the viewed machine\'s', async () => {
  pending = [];
  const { S, sh } = shell();
  const p = sh.load('state');
  await tick();
  assert.equal(pending[0].url, '/v1/state');
  enter('garage'); S.state = null;
  try {
    pending[0].go(HERE);
    await p;
    assert.equal(S.state, null);
    // One view straight to another is a change too.
    const q = sh.load('state');
    await tick();
    enter('shed');
    pending[1].go(GARAGE);
    await q;
    assert.equal(S.state, null);
  } finally { leave(); }
});

test('the page: an error that comes back after the change is dropped too, and never ends the new view', async () => {
  pending = [];
  const { S, sh, failed } = shell();
  enter('garage');
  const p = sh.load('agents');
  await tick();
  leave(); S.agents = null;
  pending[0].go({ error: 'the view ended', reason: 'ended', why: 'left' }, 410);
  await p;
  assert.deepEqual(S.errors, {});
  assert.deepEqual(failed, [], 'the view\'s own handler is not asked about a read that is no longer its');
  // An error of the deck on screen is still kept.
  const q = sh.load('agents');
  await tick();
  pending[1].go({ error: 'no' }, 500);
  await q;
  assert.equal(S.errors.agents?.status, 500);
  assert.equal(failed.length, 1);
});

test('the page: the workspace\'s own lists are this machine\'s either way, so they are kept', async () => {
  pending = [];
  const { S, sh } = shell();
  const p = sh.load('machines');
  await tick();
  enter('garage');
  try {
    pending[0].go({ enabled: true, name: 'attic', machines: [] });
    await p;
    assert.equal(S.machines?.name, 'attic');
  } finally { leave(); }
});

test('every direct read: the map, a queue, the CPU list, a job, a project\'s day, a restart', async () => {
  const reads = {
    deckMap: () => queries.deckMap(), agentQueue: () => queries.agentQueue('k3f9a2'), cpuTop: () => queries.cpuTop(),
    job: () => queries.job('j1'), projectToday: () => queries.projectToday('checkout-api'), agentRestart: () => queries.agentRestart('k3f9a2'),
    read: () => queries.read('devices'),
  };
  for (const [name, read] of Object.entries(reads)) {
    // Asked here, answered after a view opened.
    pending = [];
    const p = read();
    await tick(1);
    assert.equal(pending.length, 1, name);
    enter('garage');
    pending[0].go({ nodes: [], queue: [{ text: 'attic\'s' }], top: [] });
    await assert.rejects(p, (e) => e.status === queries.STALE_VIEW, `${name}: this machine's answer shown as garage's`);
    leave();
    // An error across the change is the same: dropped.
    pending = [];
    const q = read();
    await tick(1);
    enter('garage');
    pending[0].go({ error: 'no' }, 500);
    await assert.rejects(q, (e) => e.status === queries.STALE_VIEW, `${name}: an old error`);
    // Asked in the view, answered after Leave.
    pending = [];
    const r = read();
    r.catch(() => {});
    await tick(1);
    leave();
    if (pending[0]) {
      pending[0].go({ nodes: [{ id: 'g1' }] });
      await assert.rejects(r, (e) => e.status === queries.STALE_VIEW, `${name}: garage's answer shown as this machine's`);
    } else {
      await r.catch(() => {}); // a view never asks the network for this: it answered at once, in the view
    }
    // Nothing changed: the answer comes through.
    pending = [];
    const ok = read();
    await tick(1);
    pending[0].go({ fine: true });
    assert.deepEqual(await ok, { fine: true }, name);
  }
});

test('the epoch moves on every change of view, and only then', () => {
  const at = queries.viewEpoch();
  queries.setView('garage');
  assert.equal(queries.viewEpoch(), at + 1);
  queries.viewOf(); queries.viewEpoch();
  assert.equal(queries.viewEpoch(), at + 1);
  queries.setView('');
  assert.equal(queries.viewEpoch(), at + 2);
});
