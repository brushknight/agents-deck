// Screenshots of every view of the web dashboard, against a fresh demo deck
// per test (e2e/deck.mjs), at each size in playwright.config.mjs.
//
// What changes from run to run is held still or masked:
// - the browser's clock is the deck's own time when the test starts and
//   stands still (timers run only when the test moves the clock), so
//   relative times ("28m ago", "needs you · 4m") and the pets' frames come
//   out the same every time;
// - times of day, dates, temporary folders and log lines are masked: their
//   text is replaced by a fixed word, so the layout around them stays the
//   same, and the box is painted over (MASKED below).
//
// A page taller than the window is shot whole: the window grows until
// nothing scrolls. Pages that fill the window (the map, the panel view)
// are shot at the window's size.

import { test as base, expect } from '@playwright/test';
import { startDeck } from './deck.mjs';

const test = base.extend({
  deck: async ({}, use) => {
    const deck = await startDeck();
    try { await use(deck); } finally { await deck.stop(); }
  },
  // The page's requests still on their way, and its two event streams: a
  // screenshot waits until both streams answered and no request is open.
  page: async ({ page }, use) => {
    const open = new Set(), streams = new Set();
    const stream = (r) => /\/events$/.test(new URL(r.url()).pathname);
    page.on('request', (r) => { if (!stream(r)) open.add(r); });
    page.on('response', (r) => { if (stream(r.request())) streams.add(new URL(r.url()).pathname); });
    for (const ev of ['requestfinished', 'requestfailed']) page.on(ev, (r) => open.delete(r));
    page.busy = () => open.size + (2 - streams.size);
    await use(page);
  },
});

// What depends on the time of day, on the machine or on the free port the
// deck got. A selector, or { in, named, is, sel }: sel inside the element
// matching `in` whose child matching `named` reads exactly `is`.
const row = (is, sel = '.sub') => ({ in: '.row', named: '.nm', is, sel });
const MASKED = [
  // Troubleshoot: when the service started, the demo's log lines (stamped
  // with the time), and its temporary data folder and log file.
  row('Restart the service'),
  row('Data folder'),
  row('Log'),
  'ul.log li',
  // Agents: where each tool was found (tmux is the tests' own, in a
  // temporary folder); the MCP address (the free port); the CPU line (the
  // deck's own CPU use, and whether a reading came yet).
  '.tools .tool .dt',
  { in: '.ln', named: '.kl', is: 'Clients connect to', sel: '.w' },
  '#cpu .row.thin .sub',
  // The kit: reset times and "out of usage until", as times of day.
  '.kit .urow .t',
  '.kit .uhint',
];

// The page key of each page's session (signIn), for the test's own reads.
const keys = new WeakMap();

// signIn starts a session the way the page does when a login link opens it:
// it trades the link's one-time code (POST /session) for the cookie, which
// the page's requests then send, and the page key, which the page finds
// where the login keeps it.
async function signIn(page, deck) {
  const code = new URL(await deck.loginURL()).searchParams.get('code');
  const r = await page.request.post(`${deck.url}/session`, { headers: { Origin: deck.url }, data: { code, next: '/' } });
  expect(r.ok()).toBeTruthy();
  const { key } = await r.json();
  expect(key).toBeTruthy();
  keys.set(page, key);
  await page.addInitScript((k) => { try { localStorage.setItem('session.key', k); } catch (e) { /* a page with no storage */ } }, key);
}

// read asks the deck's API as the signed-in page does: the cookie and the key.
async function read(page, deck, path) {
  return (await page.request.get(`${deck.url}${path}`, { headers: { 'X-Deck-Key': keys.get(page) } })).json();
}

// open signs in, stops the clock at the deck's time and opens path.
async function open(page, deck, path) {
  await signIn(page, deck);
  // The deck checks its boards' firmware for a moment after it starts:
  // wait for that, or a page could show the boards before and after.
  await expect.poll(async () => {
    const r = await read(page, deck, '/admin/v1/devices');
    return (r.devices || []).filter((d) => d.status?.state === 'checking').length;
  }, { timeout: 10_000 }).toBe(0);
  const state = await read(page, deck, '/v1/state');
  const now = Date.parse(state.server.time);
  await page.clock.install({ time: now });
  await page.clock.pauseAt(now + 1000);
  await page.goto(`${deck.url}${path}`);
  await settle(page);
}

// settle waits until the page has drawn what it loads, then runs its timers
// for two seconds of its (stopped) clock, and waits for its transitions.
async function settle(page) {
  await page.waitForFunction(() => !document.querySelector('section:not([hidden]) .body[aria-busy="true"]'));
  await page.clock.runFor(2000);
  await page.evaluate(() => document.fonts.ready);
  await still(page);
}

// still waits until the page is done: both event streams answered (their
// first events redraw parts of the page), no request is on its way, no
// transition or other finite animation runs (a sidebar sliding in, a
// button's focus: they run on the browser's real clock), and the page
// hasn't changed for half a second. The endless animations (the pets) are
// frozen by toHaveScreenshot itself.
async function still(page) {
  let last = '';
  for (let quiet = 0, i = 0; quiet < 5; i++) {
    const { running, sig } = await page.evaluate(() => ({
      running: document.getAnimations()
        .filter((a) => a.playState === 'running' && Number.isFinite(a.effect?.getComputedTiming().endTime)).length,
      sig: `${document.body.innerHTML.length}:${document.documentElement.scrollHeight}`,
    }));
    quiet = running || page.busy() || sig !== last ? 0 : quiet + 1;
    last = sig;
    if (i === 200) throw new Error(`the page is still busy after 20 s: ${running} animations, ${page.busy()} requests or streams`);
    await new Promise((r) => setTimeout(r, 100));
  }
}

// mask replaces the text of what MASKED names and returns locators for it.
async function mask(page) {
  const n = await page.evaluate((list) => {
    let i = 0;
    for (const m of list) {
      const { in: within, named, is, sel } = typeof m === 'string' ? { sel: m } : m;
      const scopes = within ? [...document.querySelectorAll(within)].filter((r) => r.querySelector(named)?.textContent.trim() === is) : [document];
      for (const r of scopes) {
        for (const el of r.querySelectorAll(sel)) {
          el.textContent = 'masked';
          el.setAttribute('data-e2e-mask', '');
          i++;
        }
      }
    }
    return i;
  }, MASKED);
  return n ? [page.locator('[data-e2e-mask]')] : [];
}

async function shot(page, name, { whole = true } = {}) {
  // Whole: grow the window until nothing scrolls (the page, or a pane of its
  // own such as the open sidebar), so every part is in the shot and nothing
  // sits at a scroll position. The closed sidebar (inert) doesn't count.
  for (let i = 0; whole && i < 4; i++) {
    const more = await page.evaluate(() => Math.max(0, ...[...document.querySelectorAll('*')]
      .filter((el) => el.scrollHeight > el.clientHeight && !el.closest('[inert], [aria-hidden="true"]')
        && (el === document.documentElement || /auto|scroll/.test(getComputedStyle(el).overflowY)))
      .map((el) => el.scrollHeight - el.clientHeight)));
    if (!more) break;
    const size = page.viewportSize();
    await page.setViewportSize({ width: size.width, height: size.height + more });
    await page.clock.runFor(500);
    await still(page);
  }
  await expect(page).toHaveScreenshot(`${name}.png`, { mask: await mask(page) });
}

const PAGES = ['home', 'agents', 'telegram', 'boards', 'network', 'general', 'updates', 'troubleshoot', 'about', 'start'];

for (const p of PAGES) {
  test(`page ${p}`, async ({ page, deck }) => {
    await open(page, deck, `/settings#${p}`);
    await shot(page, `page-${p}`);
  });
}

test('page map', async ({ page, deck }) => {
  await open(page, deck, '/settings#map');
  await shot(page, 'page-map', { whole: false });
});

test('page board', async ({ page, deck }) => {
  await open(page, deck, '/settings#board/round-28-a1b2c3');
  await shot(page, 'page-board');
});

test('page new board', async ({ page, deck }) => {
  await open(page, deck, '/settings#boards');
  await page.getByRole('button', { name: 'Set it up' }).first().click();
  await settle(page);
  await shot(page, 'page-new-board');
});

// The agent that asks for permission: the sidebar and the page show the most.
const ASKS = 'h0m3l4';

test('agent sidebar', async ({ page, deck }) => {
  await open(page, deck, `/settings#home/${ASKS}`);
  await shot(page, 'agent-sidebar');
});

test('agent page', async ({ page, deck }) => {
  await open(page, deck, `/settings#agent/${ASKS}`);
  await shot(page, 'agent-page');
});

// Restart on the agent page: an idle Claude agent restarts at one click on
// its own conversation, and the note says how it goes; one that asks needs
// a second click (the CLI's --force).
const IDLE = 'scr4tc';

test('agent page restarts an idle agent', async ({ page, deck }) => {
  const asked = [];
  page.on('request', (r) => { if (r.method() === 'POST' && new URL(r.url()).pathname === `/admin/v1/agents/${IDLE}/restart`) asked.push(r.postDataJSON()); });
  await open(page, deck, `/settings#agent/${IDLE}`);
  await page.locator('[data-k="restart"]').click();
  await expect(page.locator('.abnote')).toHaveText(/Restarting on its own conversation/);
  expect(asked).toEqual([{ force: false }]);
  // The page reads the restart every half second of its (stopped) clock.
  await expect.poll(async () => {
    await page.clock.runFor(500);
    return page.locator('.abnote').textContent();
  }, { timeout: 20_000 }).toMatch(/^Restarted on its own conversation/);
});

test('agent page asks twice to restart an agent that asks', async ({ page, deck }) => {
  const asked = [];
  page.on('request', (r) => { if (r.method() === 'POST' && /\/restart$/.test(new URL(r.url()).pathname)) asked.push(r); });
  await open(page, deck, `/settings#agent/${ASKS}`);
  const b = page.locator('[data-k="restart"]');
  await b.click();
  await expect(b).toHaveText('Again: restart anyway');
  expect(asked.length).toBe(0);
});

test('pet view', async ({ page, deck }) => {
  await open(page, deck, `/settings#home/${ASKS}`);
  await page.locator('[data-k="bar-pet"]').click();
  await settle(page);
  await shot(page, 'pet-view');
});

test('panel view', async ({ page, deck }) => {
  await open(page, deck, '/settings?panel#home');
  await shot(page, 'panel-view', { whole: false });
});

test('map with the sidebar', async ({ page, deck }) => {
  await open(page, deck, `/settings#map/${ASKS}`);
  await shot(page, 'map-sidebar', { whole: false });
});

// The kit: every atom and molecule once (pages/KitPage.js); only at #kit.
test('kit', async ({ page, deck }) => {
  await open(page, deck, '/settings#kit');
  await shot(page, 'kit');
});

// An agent whose egg is ready hatches when you open its full page, as it
// does in the sidebar (features.md: "when you open that agent").
const READY_EGG = 'k3f9a2';

test('agent page hatches a ready egg', async ({ page, deck }) => {
  const hatches = [];
  page.on('request', (r) => { if (r.method() === 'POST' && new URL(r.url()).pathname === `/v1/agents/${READY_EGG}/pet/hatch`) hatches.push(r); });
  await open(page, deck, `/settings#agent/${READY_EGG}`);
  expect(hatches.length).toBe(1);
  await expect.poll(async () => {
    const st = await read(page, deck, '/v1/state');
    return st.agents.find((a) => a.id === READY_EGG)?.pet?.stage;
  }).not.toBe('egg');
});

// A login link, as `agentctl web` and the app's Settings window open it: the
// page trades its code for a session, goes on to the page the link names,
// and reads and listens there. The cookie without the page key, which is
// all another program on 127.0.0.1 could get from the browser, opens nothing.
test('a login link signs the browser in', async ({ page, deck }) => {
  const at = (path) => (r) => new URL(r.url()).pathname === path && r.status() === 200;
  const state = page.waitForResponse(at('/v1/state'));
  const events = page.waitForResponse(at('/v1/events'));
  await page.goto(`${await deck.loginURL()}&next=%2Fsettings#about`);
  await page.waitForURL(`${deck.url}/settings#about`);
  await state;
  await events;
  await expect(page.locator('#expired')).toBeHidden();
  const key = await page.evaluate(() => localStorage.getItem('session.key'));
  expect(key).toMatch(/^[0-9a-f]{64}$/);
  const cookies = (await page.context().cookies(deck.url)).filter((c) => c.name.startsWith('agentsterm_session_'));
  expect(cookies.length).toBe(1);
  expect(cookies[0].name).toBe(`agentsterm_session_${new URL(deck.url).port}`);
  expect(cookies[0].httpOnly).toBe(true);
  expect(cookies[0].sameSite).toBe('Strict');
  expect((await page.request.get(`${deck.url}/v1/state`)).status()).toBe(401);
  expect((await page.request.get(`${deck.url}/v1/state`, { headers: { 'X-Deck-Key': key } })).status()).toBe(200);
  // Another port of 127.0.0.1 can set a cookie of the same name with a longer
  // path, which the browser then sends first. It locks nobody out.
  await page.context().addCookies([{ name: cookies[0].name, value: 'tossed', domain: '127.0.0.1', path: '/v1' }]);
  const again = page.waitForResponse(at('/v1/state'));
  const stream = page.waitForResponse(at('/v1/events'));
  await page.reload();
  await again;
  await stream;
  await expect(page.locator('#expired')).toBeHidden();
  // Logging out ends it: the key and the cookie are worth nothing after.
  const out = await page.request.post(`${deck.url}/session/logout`, { headers: { 'X-Deck-Key': key, Origin: deck.url } });
  expect(out.status()).toBe(204);
  expect((await page.request.get(`${deck.url}/v1/state`, { headers: { 'X-Deck-Key': key, Cookie: `${cookies[0].name}=${cookies[0].value}` } })).status()).toBe(401);
});
