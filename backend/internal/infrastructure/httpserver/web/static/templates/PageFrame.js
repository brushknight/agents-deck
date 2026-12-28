// PageFrame: the column right of the menu. The bar on top (the CPU, who
// needs you, updates, boards waiting, the service), the two notices under
// it (the service isn't answering or is too old; config.json is broken),
// and the pages' sections, one shown at a time.
//
// Its markup is in settings.html: PageFrame takes the column as `el`.
//
// update(props) changes only what it is given:
//   top      null hides the bar; else { cpu, need, updates, boards, ok,
//            version }, cpu null or { text, busy, title }
//   notice   null hides the service notice; else its text
//   config   the config.json problem, '' or null for none (always text)
//   section  the section shown (a section's data-page)
//   view     what viewing another machine adds: { banners: the lines over
//            the page (organisms/ViewBanner.js), readOnly: the pages'
//            controls are off, stale: what is shown was read a while ago }
// toTop() scrolls the column to the top; focusHeading(section) moves the
// focus to that section's headline, for a screen reader after a page change.

import { h, put } from '../atoms/dom.js';

export function PageFrame({ el }) {
  const $ = (sel) => el.querySelector(sel);
  const bar = $('#topbar');
  const notice = $('#banner');
  const config = $('#config-banner');

  const cell = (n, words, href, hot, title) => h('a', { class: hot ? 'hotc' : '', href, title }, h('b', {}, String(n)), h('span', {}, words));

  // The CPU cell stays short ("92% CPU"), so the bar fits at 1024 px;
  // orange says busy.
  function drawTop(t) {
    bar.hidden = !t;
    if (!t) return;
    put(bar,
      t.cpu ? cell(t.cpu.text, 'CPU', t.cpu.busy ? '#home' : '#agents/cpu', t.cpu.busy, t.cpu.title) : null,
      cell(t.need, 'need you', '#home', t.need > 0),
      cell(t.updates, t.updates === 1 ? 'update' : 'updates', '#updates'),
      cell(t.boards, 'boards waiting', '#boards'),
      h('a', { class: 'st', href: '#troubleshoot', title: 'Troubleshoot' },
        h('span', {}, h('span', { class: 'p' }, '$'), ' agentctl status'),
        t.ok ? h('span', { class: 'okc' }, 'running') : h('span', { class: 'badc' }, 'not answering'),
        h('span', {}, t.version)));
  }

  function update(props = {}) {
    if ('top' in props) drawTop(props.top);
    if ('notice' in props) {
      if (props.notice === null) notice.hidden = true;
      else { notice.hidden = false; notice.textContent = props.notice; }
    }
    if ('config' in props) {
      config.hidden = !props.config;
      config.textContent = props.config || '';
    }
    if ('view' in props) {
      const v = props.view || {};
      const slot = $('#view-banners');
      const banners = (v.banners || []).filter(Boolean);
      slot.hidden = !banners.length;
      slot.replaceChildren(...banners);
      const page = $('.page');
      page.classList.toggle('vro', !!v.readOnly);
      page.classList.toggle('stale', !!v.stale);
      lock(!!v.readOnly);
    }
    if ('section' in props) el.querySelectorAll('.page > section').forEach((s) => { s.hidden = s.dataset.page !== props.section; });
  }

  // lock: while another machine's deck is shown, the pages' controls are
  // off: every button, switch and field of the open page is disabled (the
  // tabs that only change what is shown stay). The page calls it again
  // after each draw. Whatever stays on by mistake is refused by the client
  // (data/client.js setViewOnly).
  const KEEP = '[data-k^="home-view"], [data-k^="view"], [role="tab"], .tabs button, .seg.nav button';
  let locked = false;
  // The pages draw themselves again all the time: what they draw while
  // locked is locked as it arrives.
  const watcher = typeof MutationObserver === 'function' ? new MutationObserver(() => { if (locked) lock(true); }) : null;
  function lock(on = locked) {
    const page = $('.page');
    if (!on && !locked) return;
    if (watcher && on !== locked) { if (on) watcher.observe(page, { childList: true, subtree: true }); else watcher.disconnect(); }
    locked = on;
    page.querySelectorAll('button, input, select, textarea').forEach((c) => {
      if (on) {
        if (c.disabled || c.matches(KEEP)) return;
        c.disabled = true;
        c.setAttribute('data-vro', '');
      } else if (c.hasAttribute('data-vro')) {
        c.disabled = false;
        c.removeAttribute('data-vro');
      }
    });
    page.querySelectorAll('a.tile.free').forEach((a) => { if (on) a.setAttribute('aria-disabled', 'true'); else a.removeAttribute('aria-disabled'); });
  }

  function toTop() { el.scrollTop = 0; }

  function focusHeading(section) {
    const hd = el.querySelector(`.page > section[data-page="${section}"] h1`);
    if (hd) { hd.tabIndex = -1; hd.focus({ preventScroll: true }); }
  }

  return { el, update, toTop, focusHeading, lock };
}
