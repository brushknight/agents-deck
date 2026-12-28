// agents deck's dashboard starts here. This is the browser adapter: the one
// script that talks to the browser beyond the document (the address and its
// history, what this browser remembers, the clipboard, the window, the
// app's bridge and the page-wide listeners). The pages and their parts are
// in the layer folders (docs/frontend.md); pages/app.js wires them and gets
// the browser from here as one argument.

import { App } from './pages/app.js';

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

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (e) {
    const ta = document.createElement('textarea');
    ta.setAttribute('aria-hidden', 'true');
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

// What the pages get of the browser (pages/app.js names each).
const browser = {
  inApp: !!APP,
  appPost,
  hash: () => location.hash,
  go: (hash) => { location.hash = hash; },
  replaceAddress: (url) => history.replaceState(null, '', url),
  dropSearch: () => history.replaceState(null, '', location.pathname + location.hash),
  openDashboard: () => { location.href = '/'; },
  panelAsked: () => new URLSearchParams(location.search).has('panel'),
  // A login link (/login?code=...&next=...): its one-time code and where it
  // leads, or null on any other address. arrive(path) goes on from it, with
  // the address's own #page, and leaves the link out of the tab's history.
  loginLink: () => {
    if (location.pathname !== '/login') return null;
    const q = new URLSearchParams(location.search);
    return { code: q.get('code') || '', next: q.get('next') || '' };
  },
  arrive: (path) => { location.replace(path + location.hash); },
  read: (key) => { try { return localStorage.getItem(key); } catch (e) { return null; /* private window */ } },
  write: (key, value) => { try { localStorage.setItem(key, value); } catch (e) { /* private window */ } },
  copy: copyText,
  viewport: () => ({ width: window.innerWidth, height: window.innerHeight }),
  dpr: () => window.devicePixelRatio || 1,
  still: () => !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches,
  visible: () => document.visibilityState === 'visible',
};

const app = App(browser);

// The page-wide listeners and timers, in the order the page has always set
// them: the window's size, closing the Linked menu (a click elsewhere, Esc),
// the Bluetooth list while it looks for boards, the deck's keys and Esc over
// the map (before the map's own keys), the address, coming back to the tab,
// and reading again every 4 seconds.
window.addEventListener('resize', app.resize);
document.addEventListener('click', app.menus.click);
document.addEventListener('keydown', app.menus.key);
setInterval(app.btPoll, 2000);
document.addEventListener('keydown', app.keydown);
document.addEventListener('keydown', app.mapEsc, true);

app.fold(browser.read('settings.sidebar') === 'folded');

window.addEventListener('hashchange', () => app.route(false));
document.addEventListener('visibilitychange', () => { if (!document.hidden) app.refresh(true); });
setInterval(() => app.refresh(false), 4000);

app.start();
