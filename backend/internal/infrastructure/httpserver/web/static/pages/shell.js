// The shell's part of every page: the menu, the column beside it with the
// bar on top and its notices, the toasts and "Your session ended"
// (templates/), and what keeps them current: whether the service answers,
// the reads (load), the menu's counts and the bar on top, the folded menu.
//
// Shell(ctx):
//   store      the page's state (S in pages/app.js): load keeps each read
//              there, by its name, and its error in store.errors
//   inApp      in the app's own window ("Your session ended" says so)
//   remember(on)  keeps the folded menu in this browser (the page has the
//              storage)
//   page(name) the router's page by its name (its top: false has no bar)
//   viewed()   the machine whose deck is on screen, '' for this one
//   readFailed(error)  a read was refused: true when the page took it (a
//              view of another machine ended, pages/viewing.js)
// It returns { sidebar, frame, connected(), setConn(ok, why), showExpired(),
// toast(msg, bad), busy(button, fn, done), load(what), loadAll(...names),
// showSystem(system), drawTop(), setFolded(on) }.

import { setSkew } from '../rules/clock.js';
import { pct } from '../rules/formats.js';
import { asksYou } from '../rules/agent.js';
import { plural } from '../rules/words.js';
import { boardsWaiting, updatesReady } from '../rules/ready.js';
import { tgNeedCountOf } from '../rules/telegram.js';
import { machineOf, cpuOf } from '../rules/cpu.js';
import { critter } from '../atoms/sprite.js';
import { Sidebar } from '../templates/Sidebar.js';
import { PageFrame } from '../templates/PageFrame.js';
import { Toasts } from '../templates/Toasts.js';
import { SessionEnded } from '../templates/SessionEnded.js';
import { onClient } from '../data/client.js';
import * as queries from '../data/queries.js';

export function Shell({ store: S, inApp, remember, page, readFailed, viewed }) {
  const $ = (sel, el = document) => el.querySelector(sel);

  // Their markup is in settings.html; the templates keep it current.
  const sidebar = Sidebar({
    el: $('#side'),
    logo: critter({ hat: { shape: 'propeller', color: 'blue' }, spin: true, cut: '#141412' }),
    onFold: () => setFolded(!document.documentElement.classList.contains('folded')),
  });
  const frame = PageFrame({ el: $('#main') });
  const toasts = Toasts({ el: $('#toast') });
  const sessionEnded = SessionEnded({ el: $('#expired') });

  const agentsList = () => S.state?.agents || [];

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
    sessionEnded.update({ open: true, inApp });
  }

  function toast(msg, bad) {
    toasts.update({ message: msg, bad });
  }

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

  // load reads one thing (data/queries.js read) into the state; an error
  // stays in store.errors until the next good read.
  // A read answered after the deck on screen changed (a view opened, left or
  // ended) is the other machine's: neither its answer nor its error is kept.
  async function load(what) {
    const at = queries.viewEpoch();
    const moved = () => at !== queries.viewEpoch() && !['machines', 'views'].includes(what);
    try {
      const r = await queries.read(what);
      if (moved()) return S[what];
      S[what] = what === 'accounts' ? (r?.accounts || []) : r;
      if (what === 'system' || what === 'settings') showConfigProblem(r?.configProblem);
      if (what === 'state' && r?.server?.time) setSkew(Date.parse(r.server.time) - Date.now());
      delete S.errors[what];
    } catch (e) {
      if (e?.status === queries.STALE_VIEW || moved()) return S[what];
      if (!readFailed?.(e)) S.errors[what] = e;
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

  // showSystem: the menu's counts (who needs you, boards waiting, updates)
  // and the bar on top follow the system's answer.
  function showSystem(sys) {
    if (!sys) return;
    S.system = sys;
    setConn(connOK);
    const tg = tgNeedCountOf(S.state), agents = agentsList().filter(asksYou).length, need = agents + tg;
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
    const show = !!S.page && page(S.page)?.top !== false;
    if (!show) { frame.update({ top: null }); return; }
    const sys = S.system || {};
    const c = cpuOf(S.system);
    frame.update({
      top: {
        cpu: c ? { text: pct(c.percent), busy: c.busy, title: c.busy ? `The ${machineOf(S.system)} is busy` : null } : null,
        need: agentsList().filter(asksYou).length + tgNeedCountOf(S.state),
        updates: updatesReady(sys),
        boards: boardsWaiting(sys),
        ok: connOK,
        version: [sys.version, viewed?.()].filter(Boolean).join(' · '),
      },
    });
  }

  // The sidebar folds to an icon rail; the choice is remembered in this
  // browser only.
  function setFolded(on) {
    document.documentElement.classList.toggle('folded', on);
    sidebar.update({ folded: on });
    remember(on);
  }

  return {
    sidebar, frame, connected: () => connOK,
    setConn, showExpired, toast, busy, load, loadAll, showSystem, drawTop, setFolded,
  };
}
