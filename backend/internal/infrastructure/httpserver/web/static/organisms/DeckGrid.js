// DeckGrid: the 4 x 4 grid, one page of the deck: the agents' tiles in their
// spots, and the free cells between them. A free cell starts an agent there
// (#start/<slot>); the first one on a page says so. On the "Needs you"
// screen the free cells are blank.
//
// DeckGrid({ cls, label }): the grid's classes and its label for screen
// readers. update(props) puts the cells in, moving only what moved:
//   agents     the agents from /v1/state
//   page       the page to show
//   spots      instead of a page: the "Needs you" screen's 16 spots, an
//              agent or null each (rules/deckPages.js needsYouSpots)
//   tile(a)    the agent's tile element (the page keeps one per agent)
//   drop(el, slot)   makes a free cell take a dragged tile (optional)
//   label      false: no free cell says "Start an agent"
//   off        true: the grid empties (Home by project)
//   slide      1 or -1: the tiles slide in from the side turned to
// FreeCell(slot, label, drop) is the free cell, for the empty deck.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { SPOTS } from '../rules/deckPages.js';

export function FreeCell(slot, label, drop) {
  const el = h('a', { class: 'tile free', href: `#start/${slot}`, 'aria-label': `A free spot: start an agent in spot ${slot % SPOTS + 1} of page ${Math.floor(slot / SPOTS) + 1}` },
    label ? h('span', { class: 'fs' }, icon('plus', 20, 1.8), h('span', { class: 'tm' }, 'Start an agent')) : null);
  if (drop) drop(el, slot);
  return el;
}

// cells: the page's 16 spots, tiles and free ones, in order.
function cells({ agents, page, tile, drop, label = true }) {
  const at = new Map(agents.map((a) => [a.slot, a]));
  const out = [];
  let labelled = !label;
  for (let i = 0; i < SPOTS; i++) {
    const slot = page * SPOTS + i;
    const a = at.get(slot);
    if (a) out.push(tile(a));
    else { out.push(FreeCell(slot, !labelled, drop)); labelled = true; }
  }
  return out;
}

// reconcile puts want into parent in order, moving only what moved.
export function reconcile(parent, want) {
  want.forEach((el, i) => { if (parent.children[i] !== el) parent.insertBefore(el, parent.children[i] || null); });
  while (parent.children.length > want.length) parent.lastChild.remove();
}

export function DeckGrid({ cls = 'grid4', label } = {}) {
  const el = h('div', { class: cls, 'aria-label': label });
  function update(props) {
    const want = props.off ? []
      : props.spots ? props.spots.map((a) => (a ? props.tile(a) : h('div', { class: 'tile free nyfree', 'aria-hidden': 'true' })))
        : cells(props);
    reconcile(el, want);
    if (props.slide) {
      el.classList.remove('slide-next', 'slide-prev');
      void el.offsetWidth; // restart the animation
      el.classList.add(props.slide > 0 ? 'slide-next' : 'slide-prev');
    }
  }
  return { el, update };
}
