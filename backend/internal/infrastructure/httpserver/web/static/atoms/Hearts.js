// Hearts: a pet's strength as pixel hearts, full up to its hearts, the rest
// empty (art/hearts.js).
//
// props: hearts (how many are full), cls (the row's class), onOrange (dark
// hearts, for the orange sidebar). update(props) draws them again.

import { h, svgNode } from './dom.js';
import { heartSVG } from '../art/hearts.js';
import { MAX_HEARTS } from '../rules/levels.js';

export function Hearts(props) {
  const el = h('span', { class: props.cls || null });
  function update({ hearts = 0, onOrange = false }) {
    el.replaceChildren(...Array.from({ length: MAX_HEARTS }, (_, i) => svgNode(heartSVG(i < hearts, onOrange))));
  }
  update(props);
  return { el, update };
}
