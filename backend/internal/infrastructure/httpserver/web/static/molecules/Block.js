// Block: the box a page's rows sit in (blk); cls adds pad, err, stats4...
//
// props: cls, role (alert for a problem), rows (elements). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';

const classOf = (cls) => `blk ${cls || ''}`.trim();

export function Block(props) {
  const el = h('div', { class: classOf(props.cls), role: props.role });
  function update({ cls, rows = [] }) {
    el.className = classOf(cls);
    put(el, ...rows);
  }
  update(props);
  return { el, update };
}
