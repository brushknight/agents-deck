// Machines, Remove (pages/MachinesPage.js): another machine's row offers
// Remove; this machine's row never does (it keeps Leave). The first press
// arms it and says under the row what removing does; the second removes,
// once, through POST /admin/v1/machines/remove (the route agentctl
// machines remove uses). A machine out of reach can be removed too: it
// learns when it is next seen. When the service refuses, the row says why.
//
// A small stand-in for the DOM. Plain Node, no packages:
// node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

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

let sent = [];
let reply = () => new Response(JSON.stringify({ name: 'garage', told: true }), { status: 200, headers: { 'Content-Type': 'application/json' } });
globalThis.fetch = async (url, o) => {
  if (String(url).includes('/machines/remove') && o?.method === 'POST') { sent.push(JSON.parse(o.body)); return reply(); }
  return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } });
};

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { MachinesPage } = await import(new URL('pages/MachinesPage.js', statics).href);
const { removeWhat, removeDone, removeError } = await import(new URL('rules/machines.js', statics).href);

const texts = (el) => [el.textContent, ...el.children.flatMap((c) => texts(c))].join(' ');
const find = (el, fn) => (fn(el) ? el : el.children.map((c) => find(c, fn)).find(Boolean));
const tick = (ms) => new Promise((r) => setTimeout(r, ms));
const cls = (el) => el.className || el.attrs.class || '';

const machines = { enabled: true, name: 'attic', color: 1, words: { away: 'out of reach' }, members: [],
  machines: [
    { name: 'garage', color: 2, reachable: true, rttMs: 4 },
    { name: 'studio', color: 4, reachable: false },
  ] };
const agents = [{ id: 'a1', machine: 'garage' }, { id: 'a2', machine: 'garage' }, { id: 'a3', machine: 'studio' }];

function setup() {
  const el = new El('div');
  const page = MachinesPage({ el });
  const toasts = [];
  let reloads = 0;
  const props = {
    arg: '', machines, settings: {}, system: { platform: 'darwin/arm64' }, agents,
    busy: async (b, fn) => fn(), toast: (t, bad) => toasts.push([t, !!bad]), copy: () => {}, patch: () => {}, reload: async () => { reloads++; }, go: () => {},
    redraw: (force) => page.update({ ...props, force }),
  };
  page.update({ ...props, force: true });
  const byKey = (k) => find(el, (x) => x.attrs['data-k'] === k);
  return { el, page, props, toasts, byKey, reloads: () => reloads };
}

test('Remove is on every other machine\'s row, never on this machine\'s, which keeps Leave', () => {
  sent = [];
  const { byKey } = setup();
  assert.ok(byKey('mn-remove-garage'));
  assert.ok(byKey('mn-remove-studio'), 'a machine out of reach has no Remove');
  assert.equal(byKey('mn-remove-attic'), undefined, 'this machine\'s row offers Remove');
  assert.ok(byKey('mn-leave'));
});

test('the first press arms Remove and says what happens; a redraw keeps it; the second removes, once', async () => {
  sent = [];
  const { el, page, props, toasts, byKey } = setup();
  const b = byKey('mn-remove-garage');
  b.on.click();
  assert.equal(sent.length, 0, 'one press removed');
  assert.match(b.textContent, /Again: remove garage/);
  assert.match(cls(b), /\barmed\b/);
  const note = texts(byKey('mn-remove-note-garage'));
  assert.match(note, /cut off at once/);
  assert.match(note, /Its 2 agents leave this deck/);
  assert.match(note, /Every other machine here \(studio\) is told/);
  assert.match(note, /only with a new join code/);

  page.update({ ...props, force: true });
  assert.equal(byKey('mn-remove-garage'), b, 'a redraw made a fresh Remove, dropping the first press');
  assert.match(b.textContent, /Again: remove garage/);

  let answer;
  reply = () => new Promise((r) => { answer = () => r(new Response(JSON.stringify({ name: 'garage', told: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })); });
  b.on.click();
  await tick(10);
  assert.deepEqual(sent, [{ name: 'garage' }]);
  const during = byKey('mn-remove-garage');
  assert.equal(during.disabled, true, 'Remove is pressable while one is on its way');
  assert.match(during.textContent, /Removing/);
  assert.match(texts(el), /Removing garage/);
  during.on.click(); during.on.click();
  assert.equal(sent.length, 1, 'Remove went more than once');
  answer();
  await tick(20);
  assert.deepEqual(toasts, [['Removed garage. It heard, and every other machine here is told.', false]]);
});

test('a machine out of reach: Remove still works, and it learns when it is next seen', async () => {
  sent = [];
  reply = () => new Response(JSON.stringify({ name: 'studio', told: false }), { status: 200, headers: { 'Content-Type': 'application/json' } });
  const { toasts, byKey } = setup();
  const b = byKey('mn-remove-studio');
  b.on.click();
  const note = texts(byKey('mn-remove-note-studio'));
  assert.match(note, /studio is out of reach\. Removing it still works now/);
  assert.match(note, /garage is told now\. studio learns it was removed when it is next seen/);
  b.on.click();
  await tick(20);
  assert.deepEqual(sent, [{ name: 'studio' }]);
  assert.match(toasts[0][0], /couldn't be reached: it learns it was removed when it is next seen/);
});

test('when the service refuses, the row says why in plain words', async () => {
  sent = [];
  reply = () => new Response(JSON.stringify({ error: 'admin scope needed' }), { status: 403, headers: { 'Content-Type': 'application/json' } });
  let s = setup();
  s.byKey('mn-remove-garage').on.click(); s.byKey('mn-remove-garage').on.click();
  await tick(20);
  assert.match(texts(s.byKey('mn-remove-note-garage')), /Only an admin can remove a machine\. Run agentctl machines remove garage on this machine/);
  assert.equal(s.toasts.length, 0);
  assert.equal(s.byKey('mn-remove-garage').textContent, 'Remove', 'after a refusal Remove is not ready again');

  reply = () => new Response(JSON.stringify({ error: 'no machine called "studio": agentctl machines lists them' }), { status: 404, headers: { 'Content-Type': 'application/json' } });
  s = setup();
  s.byKey('mn-remove-studio').on.click(); s.byKey('mn-remove-studio').on.click();
  await tick(20);
  assert.match(texts(s.byKey('mn-remove-note-studio')), /studio is already gone: another machine removed it, or it left/);
  assert.equal(s.reloads(), 1, 'an already-gone machine leaves the list stale');
});

test('removeWhat, removeDone, removeError', () => {
  assert.deepEqual(removeWhat({ name: 'garage', reachable: true }, 1, []), [
    'garage is cut off at once: it can no longer reach this workspace.',
    'Its 1 agent leaves this deck. It keeps running on garage itself.',
    'garage can come back only with a new join code.',
  ]);
  const away = removeWhat({ name: 'studio', reachable: false }, 0, ['garage', 'loft']);
  assert.equal(away[1], 'It is cut off here at once. None of its agents are on this deck.');
  assert.match(away[2], /^garage, loft are told now\./);
  assert.match(removeDone('garage', true), /It heard/);
  assert.match(removeError('garage', { status: 500, message: 'disk full' }), /disk full/);
  assert.match(removeError('garage', { status: 404, message: 'This service is too old for Settings: update agents deck.' }), /too old/);
});

test('settings.css: the armed Remove stays readable under hover, and its note is red', () => {
  const css = readFileSync(new URL('settings.css', statics), 'utf8');
  assert.match(css, /\.btn\.armed, \.btn\.armed:hover:not\(:disabled\) \{ background: var\(--bad\); border-color: var\(--bad\); color: var\(--term\); \}/);
  assert.match(css, /\.mnnote\.bad \{ border-left-color: var\(--bad\); \}/);
});
