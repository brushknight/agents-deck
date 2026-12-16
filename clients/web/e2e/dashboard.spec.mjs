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
// A page taller than the window is shot whole: the window grows to the
// page's height first. Pages that fill the window (the map, the panel view)
// are shot at the window's size.

import { test as base, expect } from '@playwright/test';
import { startDeck } from './deck.mjs';

const test = base.extend({
  deck: async ({}, use) => {
    const deck = await startDeck();
    try { await use(deck); } finally { await deck.stop(); }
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
];

// open signs in, stops the clock at the deck's time and opens path.
async function open(page, deck, path) {
  const login = await page.request.get(await deck.loginURL());
  expect(login.ok()).toBeTruthy();
  const state = await (await page.request.get(`${deck.url}/v1/state`)).json();
  const now = Date.parse(state.server.time);
  await page.clock.install({ time: now });
  await page.clock.pauseAt(now + 1000);
  await page.goto(`${deck.url}${path}`);
  await settle(page);
}

// settle waits until the page has drawn what it loads, then runs its timers
// for two seconds of its (stopped) clock.
async function settle(page) {
  await page.waitForFunction(() => !document.querySelector('section:not([hidden]) .body[aria-busy="true"]'));
  await page.clock.runFor(2000);
  await page.evaluate(() => document.fonts.ready);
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
  if (whole) {
    const size = page.viewportSize();
    const height = await page.evaluate(() => Math.max(...[document.documentElement, document.querySelector('.main')]
      .filter(Boolean).map((el) => el.scrollHeight)));
    if (height > size.height) {
      await page.setViewportSize({ width: size.width, height });
      await page.clock.runFor(500);
    }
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
