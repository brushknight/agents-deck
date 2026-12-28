// The dashboard's session in the browser (data/client.js, data/events.js):
// the login trades a link's code for the page key, every request carries
// the key, and an event stream opens with a one-time ticket.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);

// The service, as the page sees it: every request, and the answer to give.
const sent = [];
let answer = () => ({ status: 200, body: {} });
globalThis.fetch = async (path, init = {}) => {
  sent.push({ path, method: init.method || 'GET', headers: init.headers || {}, body: init.body });
  const a = await answer(path, init);
  const text = a.body === undefined ? '' : JSON.stringify(a.body);
  return { ok: a.status >= 200 && a.status < 300, status: a.status, statusText: '', text: async () => text, json: async () => JSON.parse(text) };
};
const streams = [];
globalThis.EventSource = class {
  static CLOSED = 2;
  constructor(url) { this.url = url; this.readyState = 1; this.closed = false; streams.push(this); }
  addEventListener() {}
  close() { this.closed = true; }
};

const { onClient, login, api, upload } = await import(new URL('data/client.js', statics).href);
const { deckEvents } = await import(new URL('data/events.js', statics).href);

// What the browser remembers for the dashboard's address.
const kept = {};
let expired = 0;
onClient({ key: () => kept.key, keep: (k) => { kept.key = k; }, expired: () => { expired++; } });
const tick = () => new Promise((r) => setTimeout(r, 0));

test('a request before any login carries no key', async () => {
  sent.length = 0;
  await api('GET', '/v1/state');
  assert.equal(sent[0].headers['X-Deck-Key'], '');
});

test('the login keeps the key, and requests wait for it', async () => {
  sent.length = 0;
  let finish;
  answer = (path) => (path === '/session'
    ? new Promise((r) => { finish = () => r({ status: 200, body: { key: 'k1', next: '/settings' } }); })
    : { status: 200, body: { ok: true } });
  const going = login('code1', '/settings');
  const read = api('GET', '/v1/state'); // asked while the login is under way
  await tick();
  assert.deepEqual(sent.map((s) => s.path), ['/session'], 'a request went out before the login ended');
  assert.deepEqual(JSON.parse(sent[0].body), { code: 'code1', next: '/settings' });
  assert.equal(sent[0].method, 'POST');
  assert.equal(sent[0].headers['X-Deck-Key'], undefined);
  finish();
  assert.equal(await going, '/settings');
  assert.deepEqual(await read, { ok: true });
  assert.equal(kept.key, 'k1');
  assert.equal(sent[1].headers['X-Deck-Key'], 'k1');
});

test('writes and uploads carry the key too', async () => {
  sent.length = 0;
  answer = () => ({ status: 200, body: {} });
  await api('POST', '/v1/order', { ids: [] });
  await upload('/admin/v1/devices/x/firmware', { name: 'made-up.bin' });
  assert.deepEqual(sent.map((s) => s.headers['X-Deck-Key']), ['k1', 'k1']);
  assert.equal(sent[0].headers['Content-Type'], 'application/json');
});

test('a code that no longer works keeps the earlier key and still says where to go', async () => {
  answer = () => ({ status: 401, body: { error: 'login link expired', next: '/settings' } });
  assert.equal(await login('old', '/settings'), '/settings');
  assert.equal(kept.key, 'k1');
});

test('the login never leads off the dashboard', async () => {
  for (const next of ['//evil.example/x', 'https://evil.example', 'settings', '', 7, null]) {
    answer = () => ({ status: 200, body: { key: 'k1', next } });
    assert.equal(await login('c', '/'), '/', `next ${JSON.stringify(next)}`);
  }
  answer = () => { throw new Error('the service is down'); };
  assert.equal(await login('c', '/settings'), '/');
});

test('an event stream opens with a ticket, a new one each time', async () => {
  sent.length = 0; streams.length = 0;
  let n = 0;
  answer = (path) => (path === '/session/ticket' ? { status: 200, body: { ticket: `t${++n}&x` } } : { status: 200, body: {} });
  deckEvents.open();
  await tick(); await tick();
  assert.equal(sent[0].path, '/session/ticket');
  assert.equal(sent[0].method, 'POST');
  assert.equal(sent[0].headers['X-Deck-Key'], 'k1');
  assert.equal(streams.length, 1);
  assert.equal(streams[0].url, '/v1/events?ticket=t1%26x');
  deckEvents.open();
  await tick(); await tick();
  assert.equal(streams.length, 2);
  assert.equal(streams[0].closed, true);
  assert.equal(streams[1].url, '/v1/events?ticket=t2%26x');
});

test('no stream opens once the session ended', async () => {
  sent.length = 0; streams.length = 0; expired = 0;
  answer = () => ({ status: 401, body: { error: 'unauthorized' } });
  deckEvents.open();
  await tick(); await tick();
  assert.equal(streams.length, 0);
  assert.equal(expired, 1);
});
