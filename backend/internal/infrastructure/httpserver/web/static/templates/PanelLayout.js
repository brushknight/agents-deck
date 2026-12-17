// PanelLayout: Panel view, the deck as the wall panel draws it, for a spare
// screen: a bar (its name, the View switch, Leave), the panel's square screen
// (its head line over the grid), the legend, and the page bars under it. It
// covers the window; the menu on the left goes (the page marks <html>).
//
// props (slots, given once): view (the View switch), onLeave, head, grid,
// bars (elements). Returns { el, update(), fit(viewport) }: fit sizes the
// screen for the window ({ width, height }).

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';

// fit sizes Panel view's screen in whole pixels: 4 x 4 tiles of a whole,
// even width (so a pet centres on whole pixels), rows a little shorter than
// wide so the head line fits the square (as the wall panel does), even 6 px
// gaps; the screen lands on whole pixels, and so does every pet. Tiles never
// overlap or touch.
const PANEL = { max: 636, pad: 14, gap: 6, head: 26 };
function fitScreen(scr, g, { width, height }) {
  const barred = document.documentElement.classList.contains('barred');
  const bar = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--bar')) || 480;
  const side = width <= 900 ? 28 : barred ? bar + 60 : 380;
  const avail = Math.floor(Math.min(PANEL.max, height - 150, width - side));
  const inner = avail - 2 * PANEL.pad - 3 * PANEL.gap;
  const cell = Math.max(48, Math.floor(inner / 4) & ~1);
  const row = Math.max(48, Math.floor((inner - PANEL.head) / 4));
  scr.style.setProperty('--pc', `${cell}px`);
  scr.style.setProperty('--pr', `${row}px`);
  scr.style.width = `${4 * cell + 3 * PANEL.gap + 2 * PANEL.pad}px`;
  scr.style.height = `${PANEL.head + 4 * row + 3 * PANEL.gap + 2 * PANEL.pad}px`;
  // centred in its column: move it back onto whole pixels
  scr.style.transform = '';
  const r = scr.getBoundingClientRect();
  const dx = Math.round(r.left) - r.left, dy = Math.round(r.top) - r.top;
  if (dx || dy) scr.style.transform = `translate(${dx}px, ${dy}px)`;
  for (const el of g.querySelectorAll('.spr.pet')) {
    el.style.transform = '';
    // against its tile: the page may be sliding in (a transform on the grid)
    const p = el.getBoundingClientRect(), t = el.closest('.tile')?.getBoundingClientRect() || { left: 0, top: 0 };
    const ox = p.left - t.left, oy = p.top - t.top;
    const px = Math.round(ox) - ox, py = Math.round(oy) - oy;
    if (px || py) el.style.transform = `translate(${px}px, ${py}px)`;
  }
}

export function PanelLayout({ view, onLeave, head, grid, bars }) {
  const legend = (cls, text) => h('div', { class: 'lg' }, h('span', { class: `sw4 ${cls}`, 'aria-hidden': 'true' }), h('span', { class: 'kl' }, text));
  const screen = h('div', { class: 'pvscreen' }, head, grid);
  const el = h('div', { class: 'panelview', role: 'dialog', 'aria-label': 'Panel view' },
    h('div', { class: 'pvbar' }, h('h1', { class: 'eyebrow acc' }, 'Panel view'), h('span', { class: 'sub' }, 'as the wall panel shows it'), h('span', { class: 'sp' }),
      view,
      h('button', { type: 'button', class: 'btn sm', 'data-k': 'pv-leave', onclick: onLeave }, icon('back', 14), 'Leave · Esc')),
    h('div', { class: 'pvbody' }, h('div', { class: 'pvside' }),
      screen,
      h('div', { class: 'pvid' }, legend('w', 'needs you'), legend('r', 'context used'), legend('hg', 'hungry'), legend('i', 'idle'))),
    bars);
  return { el, update() {}, fit: (viewport) => fitScreen(screen, grid, viewport) };
}
