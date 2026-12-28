// Viewing another machine of the workspace: the switcher in the menu, the
// password prompt, the banner over the pages while another machine's deck
// is on screen, and going back to this machine when the view ends.
//
// While a view is open the page's reads come from the other machine
// (data/queries.js setView), nothing can be changed (data/client.js
// setViewOnly; the frame turns the controls off), and this machine's own
// event streams are not drawn. The password is read from the prompt once,
// sent in one request and dropped: it is never kept in this object, in the
// address, in storage or in a log.
//
// Viewing(ctx):
//   store      the page's state (S): machines, views, state, system
//   sidebar, frame   templates/Sidebar.js, templates/PageFrame.js
//   dialog     the element the prompt is put in (settings.html #view-dialog)
//   menu       the element the switcher's open list is put in (#view-menu)
//   toast(msg, bad), busy(button, fn)
//   reload()   reads everything the open page shows again and draws it
//   loadViews()  reads who views this machine again
//   now()      the time (ms)
// It returns { on(), name(), draw(), start(), menus: { click, key },
// readFailed(error), leave(), pick(row), end(name, button), closePrompt() }.

import { put } from '../atoms/dom.js';
import { ViewSwitcher } from '../organisms/ViewSwitcher.js';
import { ViewBanner } from '../organisms/ViewBanner.js';
import { ViewPrompt } from '../molecules/ViewPrompt.js';
import { rowsOf, offHint, OFF_COMMAND, SWITCHER_FOOT, problemOf, lockedNote, endedText, minutesLeft, platformWord, hereWord } from '../rules/view.js';
import { colorOf, fpShort } from '../rules/machines.js';
import { hhmm } from '../rules/time.js';
import * as queries from '../data/queries.js';
import * as commands from '../data/commands.js';
import { setViewOnly } from '../data/client.js';

export function Viewing(ctx) {
  const { store: S, sidebar, frame, dialog, menu: menuSlot } = ctx;
  let view = null; // the open view: { name, expires }
  let menuOpen = false;
  let prompt = null; // the prompt: { name, problem, busy }
  const locks = {}; // machine -> until (ms): locked out after wrong passwords

  // own: what this machine is, kept from before a view: while one is open
  // the page's state is the other machine's.
  let own = { platform: '', agents: [] };
  const keepOwn = () => { if (!view && S.system) own = { platform: S.system.platform || '', agents: S.state?.agents || own.agents }; };
  const here = () => hereWord(own.platform);

  const now = () => (ctx.now ? ctx.now() : Date.now());
  const machineOf = (name) => (S.machines?.machines || []).find((m) => m.name === name);
  const colorFor = (name) => colorOf(name === S.machines?.name ? S.machines?.color : machineOf(name)?.color);
  const multi = () => !!S.machines?.enabled && (S.machines.machines || []).length > 0;

  function rows() {
    return rowsOf(S.machines, own.agents, { viewing: view?.name || '', locks, here: here(), platform: platformWord(own.platform), viewedPlatform: view ? platformWord(S.system?.platform) : '', now: now() });
  }

  function drawSwitcher() {
    if (!multi() && !view) { menuOpen = false; sidebar.update({ switcher: null }); put(menuSlot); menuSlot.hidden = true; return; }
    const sw = ViewSwitcher({
      rows: rows(), open: menuOpen, foot: SWITCHER_FOOT, offHint, offCommand: OFF_COMMAND,
      onToggle: () => { menuOpen = !menuOpen; drawSwitcher(); if (!menuOpen) sidebar.el.querySelector('[data-k="view-pick"]')?.focus(); },
      onPick: (row) => pick(row),
    });
    sidebar.update({ switcher: sw.el });
    put(menuSlot, sw.menu);
    menuSlot.hidden = !sw.menu;
    if (sw.menu) {
      // Under the button, wherever the window's own bars put it.
      const at = sw.pick.getBoundingClientRect?.();
      if (at) { menuSlot.style.setProperty('left', `${Math.round(at.left)}px`); menuSlot.style.setProperty('top', `${Math.round(at.bottom + 6)}px`); }
    }
  }

  function banners() {
    const out = [];
    if (view) {
      const m = machineOf(view.name);
      const away = !m || m.reachable === false;
      out.push(ViewBanner({
        kind: away ? 'away' : 'viewing', machine: { name: view.name, color: colorFor(view.name) }, left: minutesLeft(view.expires, now()),
        since: away && m?.awaySince ? hhmm(new Date(m.awaySince)) : '', word: S.machines?.words?.away || 'out of reach', onLeave: () => leave(),
      }).el);
    } else {
      for (const v of S.views?.views || []) {
        out.push(ViewBanner({
          kind: 'viewed', machine: { name: v.viewer, color: colorFor(v.viewer) }, since: hhmm(new Date(v.opened)), here: here(),
          onEnd: (button) => end(v.viewer, button),
        }).el);
      }
    }
    return out;
  }

  function drawFrame() {
    const m = view ? machineOf(view.name) : null;
    frame.update({ view: { banners: banners(), readOnly: !!view, stale: !!view && (!m || m.reachable === false) } });
  }

  function drawPrompt() {
    if (!prompt) { dialog.hidden = true; put(dialog); return; }
    const m = machineOf(prompt.name);
    const p = ViewPrompt({
      machine: { name: prompt.name, color: colorFor(prompt.name) }, fingerprint: fpShort(m?.caFingerprint), problem: prompt.problem,
      lockedNote: lockedNote(prompt.name, here(), !!prompt.problem?.all), here: here(), busy: prompt.busy,
      onOpen: (password) => open(prompt.name, password), onCancel: () => closePrompt(),
    });
    put(dialog, p.el);
    dialog.hidden = false;
    p.focus();
  }

  function draw() { keepOwn(); drawSwitcher(); drawFrame(); }

  // tick: the page's timer: the minutes left and who views this machine
  // follow; the switcher is left alone while it is open or has the focus.
  function tick() {
    keepOwn();
    drawFrame();
    if (!menuOpen && !document.activeElement?.closest?.('#vsw')) drawSwitcher();
  }

  function closePrompt() { prompt = null; drawPrompt(); }

  // pick: a row of the switcher was pressed. This machine's row leaves the
  // view; another machine's asks for its password, every time.
  function pick(row) {
    menuOpen = false;
    if (row.kind === 'self') { if (view) leave(); else drawSwitcher(); return; }
    if (row.disabled || row.on) { drawSwitcher(); return; }
    prompt = { name: row.name, problem: null, busy: false };
    drawSwitcher();
    drawPrompt();
  }

  // open sends the password, once. It is this function's argument and the
  // request's body, and nothing else.
  async function open(name, password) {
    prompt = { name, problem: null, busy: true };
    drawPrompt();
    let opened;
    try {
      opened = await commands.viewOpen(name, password);
    } catch (e) {
      if (e.status === 401) { prompt = null; drawPrompt(); return; }
      const problem = problemOf(e, name, now());
      if (problem.kind === 'locked') locks[name] = problem.until;
      prompt = { name, problem, busy: false };
      drawSwitcher();
      drawPrompt();
      return;
    }
    delete locks[name];
    prompt = null;
    drawPrompt();
    if (view && view.name !== name) commands.viewLeave(view.name).catch(() => {});
    view = { name, expires: opened?.expires };
    await enter();
  }

  // enter and back: the page's reads move to the other machine and back.
  // What was read before is dropped first, so nothing of one machine is
  // ever drawn under the other's name.
  const KEPT = new Set(['machines', 'views']);
  function forget() {
    for (const what of ['system', 'settings', 'devices', 'ports', 'update', 'agents', 'live', 'diag', 'state', 'telegram', 'projects', 'accounts', 'mcp', 'cpu', 'bt', 'btBoards', 'jobList']) {
      if (!KEPT.has(what)) S[what] = null;
    }
    S.errors = {};
  }

  async function enter() {
    keepOwn();
    queries.setView(view.name);
    setViewOnly(true);
    S.viewing = view.name;
    forget();
    draw();
    await ctx.reload();
    draw();
  }

  async function back(message, bad) {
    view = null;
    queries.setView('');
    setViewOnly(false);
    S.viewing = '';
    forget();
    draw();
    if (message) ctx.toast(message, bad);
    await ctx.reload();
    draw();
  }

  // leave: Leave view, or this machine's row in the switcher.
  async function leave() {
    if (!view) return;
    const name = view.name;
    view = null;
    queries.setView('');
    setViewOnly(false);
    commands.viewLeave(name).catch(() => {});
    await back();
  }

  // readFailed: a read through the view failed. 410 says the view is
  // over (it ran out, the other machine ended it, its password changed):
  // back to this machine, with why. It says whether it took the error.
  function readFailed(e) {
    if (!view) return false;
    // Out of reach: what was read last stays on screen, grey (the banner
    // says so), until the machine is back or the view ends.
    if (e?.status === 503) return true;
    if (e?.status !== 410) return false;
    const name = view.name;
    back(endedText(name, e.data?.why)).catch(() => {});
    return true;
  }

  // end: End, on "X is viewing this machine".
  async function end(name, button) {
    await ctx.busy(button, async () => {
      await commands.viewsEnd(name);
      await ctx.loadViews();
    }, `${name}'s view ended`);
    draw();
  }

  // start: the page was opened or loaded again. A view this machine's
  // service still holds from before is left: a view is asked for every
  // time, with the password.
  async function start() {
    for (const m of S.machines?.machines || []) {
      if (m.viewing) commands.viewLeave(m.name).catch(() => {});
    }
    draw();
  }

  const menus = {
    click(e) {
      if (!menuOpen || e.target?.closest?.('#vsw, #view-menu')) return;
      menuOpen = false;
      drawSwitcher();
    },
    key(e) {
      if (e.key !== 'Escape') return;
      if (prompt && !prompt.busy) { closePrompt(); return; }
      if (menuOpen) { menuOpen = false; drawSwitcher(); }
    },
  };

  return {
    on: () => !!view, name: () => view?.name || '',
    draw, tick, start, menus, readFailed, leave, pick, end, closePrompt, open,
  };
}
