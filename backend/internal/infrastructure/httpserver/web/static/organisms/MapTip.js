// MapTip: who the hovered agent is and what it is on now, for every agent on the map. From the
// design. A small window above the tile (below it when the map's top edge is too near): its state
// glyph, its full name and its state; then one line, cut to fit (molecules/MapTipCard.js). It has
// nothing to press (a click opens the sidebar, which holds the actions), so it never takes the
// pointer, and it hides while a drag, a pan, a marquee, a wheel gesture or a menu is on.
//
// props: map (the AgentMap it sits on: its cv, nodes, s, deps.agents and what it is busy with).
// Returns { box, show(id), refresh(), place() }: the map calls refresh after each render and
// place after each frame.

import { h } from '../atoms/dom.js';
import { MapTipCard } from '../molecules/MapTipCard.js';
import { tipLook, tipShown } from '../rules/mapLook.js';

const TIP = {
  above: 32, // from the tooltip's bottom to the tile's top, past the project tag, at zoom 1
  below: 14, // from the tile's bottom to the tooltip's top when it flips, at zoom 1
  margin: 8, // kept clear of the map's edges
};

class Tip {
  constructor({ map }) {
    this.map = map;
    this.id = '';
    this.sig = '';
    this.box = h('div', { class: 'maptip', role: 'tooltip', hidden: true });
    this.card = MapTipCard({ el: this.box });
    map.cv.append(this.box);
    const cv = map.cv;
    cv.addEventListener('pointermove', (e) => {
      if (e.pointerType === 'touch') return;
      const n = this.busy() ? null : e.target.closest?.('.mnode');
      this.show(n && cv.contains(n) && !n.closest('.maplegend') ? n.dataset.id : '');
    });
    cv.addEventListener('pointerleave', () => this.show(''));
    for (const ev of ['pointerdown', 'wheel', 'contextmenu']) cv.addEventListener(ev, () => this.show(''), { passive: true });
  }

  /** busy: a drag, pan, marquee, wheel gesture or menu is on. */
  busy() {
    const m = this.map;
    return !!m.drag || m.moving || !m.menu.hidden || !m.picker.hidden;
  }

  /** show turns the tooltip to an agent ("" hides it). @param {string} id */
  show(id) {
    if (id === this.id) return;
    this.map.nodes.get(this.id)?.classList.remove('tiphov');
    this.id = id;
    this.refresh();
  }

  // refresh draws the tooltip again for the agent's state now (the map calls it after each render).
  refresh() {
    const a = this.id ? this.map.deps.agents().find((x) => x.id === this.id) : null;
    const tile = this.map.nodes.get(this.id);
    if (!tipShown(a) || !tile || this.busy()) {
      tile?.classList.remove('tiphov');
      this.box.hidden = true;
      this.sig = '';
      return;
    }
    tile.classList.add('tiphov');
    const name = a.title || a.folder || 'agent';
    const t = tipLook(a);
    const sig = JSON.stringify([this.id, name, t]);
    if (sig === this.sig && !this.box.hidden) { this.place(); return; }
    this.sig = sig;
    this.card.update({ name, tip: t });
    this.box.hidden = false;
    this.place();
  }

  // place puts the tooltip above its tile, centred on it (the map calls it after each frame). It
  // flips below the tile when the map's top edge is too near, and stays inside the map, its arrow
  // still on the tile's middle.
  place() {
    if (this.box.hidden) return;
    const tile = this.map.nodes.get(this.id);
    if (!tile || this.busy()) { this.show(''); return; }
    const r = tile.getBoundingClientRect(), c = this.map.cv.getBoundingClientRect();
    const w = this.box.offsetWidth, h = this.box.offsetHeight, s = Math.min(1, this.map.s);
    const mid = r.left + r.width / 2 - c.left;
    const left = Math.max(TIP.margin, Math.min(mid - w / 2, c.width - TIP.margin - w));
    let top = r.top - c.top - Math.max(10, TIP.above * s) - h;
    const flip = top < TIP.margin;
    if (flip) top = r.bottom - c.top + Math.max(8, TIP.below * s);
    this.box.classList.toggle('dn', flip);
    this.box.style.setProperty('left', `${Math.round(left)}px`);
    this.box.style.setProperty('top', `${Math.round(top)}px`);
    this.box.style.setProperty('--tp-cx', `${Math.round(Math.max(14, Math.min(w - 14, mid - left)))}px`);
  }
}

export function MapTip(props) {
  return new Tip(props);
}
