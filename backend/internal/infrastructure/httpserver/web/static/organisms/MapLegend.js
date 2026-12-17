// MapLegend: the map's legend popover (the design), opened from the help button at the bottom
// right. On the wall (which hides that button) it opens from a button at the end of the top right
// tools, and starts closed each time the wall comes on. It shows the six agent states as the map
// draws them (made-up agents, through the map's own tile), the lines and the problem marks.
//
// props: cv (the map's canvas element; the legend puts its buttons and popover in it), tile (the
// map's tile drawing: (agent, look) => element). Returns { btn, wallBtn, pop, toggle(open) }.

import { h } from '../atoms/dom.js';
import { legendIcon, clockIcon } from '../atoms/mapIcons.js';
import { MapLegendLine, LEGEND_K } from '../molecules/MapLegendLine.js';
import { lookOf } from '../rules/mapLook.js';
import { T } from '../rules/mapRouter.js';
import { MOTION } from '../art/mapArt.js';

const LEGEND_TILE = 64; // a sample tile's width (the design)

/** legendAgent: the board's sample agent (a made-up name, a propeller hat) in one state.
 * @param {string} id @param {Object<string, any>} state */
const legendAgent = (id, state) => ({ id: `legend:${id}`, title: 'Harbor Engineer', tool: 'claude', hat: { shape: 'propeller', color: 'ink' },
  statusSince: new Date(Date.now() - 10 * 60000).toISOString(), ...state });

// The board's six states, in its order.
const legendTiles = () => [
  { label: 'working', agent: legendAgent('working', { status: 'running', activity: { tool: 'Bash' } }) },
  { label: 'waiting', agent: legendAgent('waiting', { status: 'waiting', waiting: { kind: 'permission' } }) },
  { label: 'idle', agent: legendAgent('idle', { status: 'idle' }) },
  { label: 'hungry', agent: legendAgent('hungry', { status: 'idle', unseen: true }) },
  { label: 'error', agent: legendAgent('error', { status: 'error' }) },
  { label: 'exited', agent: legendAgent('exited', { status: 'exited' }) },
];

const LEGEND_LINKS = [
  { label: 'linked with', kind: 'pipe' }, { label: 'sent', kind: 'sent' }, { label: 'back', kind: 'back' },
  { label: 'unknown sender', kind: 'unknown' }, { label: '1 an hour', kind: 1 }, { label: '2–5 an hour', kind: 2 }, { label: '6+ an hour', kind: 3 },
];

// The problem marks (the board's fglyph): the stuck clock, the error ring.
const LEGEND_MARKS = [
  { label: 'stuck', mark: () => h('span', { class: 'mlg-fg' }, clockIcon()) },
  { label: 'error', mark: () => h('span', { class: 'mlg-fg ring' }) },
];

class Legend {
  constructor({ cv, tile }) {
    this.tile = tile;
    this.pop = h('div', { class: 'maplegend', role: 'note', 'aria-label': 'Legend', hidden: true });
    // The comet heads' glow, from MOTION: the board blurs the sent head by its own px, the
    // result's by 3x (it is drawn in the sample's 3x units).
    const glow = (k, f) => k.glow.map((g) => `drop-shadow(0 0 ${g.blur * f}px ${g.color})`).join(' ') || 'none';
    this.pop.style.setProperty('--mlg-out-glow', glow(MOTION.comet.out, 1));
    this.pop.style.setProperty('--mlg-back-glow', glow(MOTION.comet.back, LEGEND_K));
    this.pop.style.setProperty('--mlg-scale', String(LEGEND_TILE / T));
    const label = 'Legend: what the tiles, lines and marks mean';
    this.btn = h('button', { type: 'button', class: 'mapbar maphbtn', 'aria-label': label, title: label, 'aria-expanded': 'false', onclick: () => this.toggle() }, legendIcon(20));
    this.wallBtn = h('button', { type: 'button', class: 'maptb maplgd', 'aria-label': label, title: label, 'aria-expanded': 'false', onclick: () => this.toggle() }, legendIcon(18));
    cv.append(this.btn, this.pop);
    cv.querySelector('.maptools')?.append(this.wallBtn);
    let wall = cv.classList.contains('wall');
    new MutationObserver(() => { if (cv.classList.contains('wall') !== wall) { wall = !wall; this.toggle(false); } }).observe(cv, { attributes: true, attributeFilter: ['class'] });
  }

  /** @param {boolean} [open] */
  toggle(open = this.pop.hidden) {
    if (open) this.fill();
    this.pop.hidden = !open;
    for (const b of [this.btn, this.wallBtn]) { b.classList.toggle('on', open); b.setAttribute('aria-expanded', String(open)); }
  }

  // fill draws the legend; the tiles again on each opening, through the map's own tile drawing.
  fill() {
    const tiles = legendTiles().map(({ label, agent }) => {
      const look = lookOf(agent);
      return h('div', { class: 'mlg-it' }, h('div', { class: 'mlg-tile', inert: true }, h('div', { class: `mnode ${look}` }, this.tile(agent, look))), label);
    });
    const row = (swatch, label) => [h('span', { class: 'mlg-sw' }, swatch), h('span', { text: label })];
    this.pop.replaceChildren(
      h('span', { class: 'mlg-k', text: 'Agents' }), h('div', { class: 'mlg-gr' }, ...tiles), h('hr'),
      h('span', { class: 'mlg-k', text: 'Links' }), h('div', { class: 'mlg-ln' }, ...LEGEND_LINKS.flatMap((l) => row(MapLegendLine({ kind: l.kind }).el, l.label))), h('hr'),
      h('span', { class: 'mlg-k', text: 'Problems' }), h('div', { class: 'mlg-ln' }, ...LEGEND_MARKS.flatMap((m) => row(m.mark(), m.label))));
  }
}

export function MapLegend(props) {
  return new Legend(props);
}
