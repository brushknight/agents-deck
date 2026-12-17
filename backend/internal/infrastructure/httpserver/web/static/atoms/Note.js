// Note: a line that explains, under what it is about (note); cls adds err...
//
// props: text, cls. update(props) changes them.

import { h } from './dom.js';

const classOf = (cls) => `note ${cls || ''}`.trim();

export function Note(props) {
  const el = h('p', { class: classOf(props.cls) }, props.text);
  function update(next) {
    if ('cls' in next) el.className = classOf(next.cls);
    if ('text' in next) el.textContent = next.text;
  }
  return { el, update };
}
