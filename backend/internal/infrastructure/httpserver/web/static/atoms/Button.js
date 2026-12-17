// Button: the command button, small (btn sm). It runs onClick; with href it
// is a link that looks like one. cls adds classes (p: the main action, d: a
// dangerous one); attrs adds attributes (data-k, aria-label...).
//
// props: text, onClick or href, cls, attrs. update(props) changes the text,
// the classes and whether it is disabled.

import { h } from './dom.js';

const classOf = (cls) => `btn sm ${cls || ''}`.trim();

export function Button(props) {
  const { text, onClick, href, cls = '', attrs = {} } = props;
  const el = 'href' in props
    ? h('a', { class: classOf(cls), href, ...attrs }, text)
    : h('button', { type: 'button', class: classOf(cls), onclick: onClick, ...attrs }, text);
  function update(next) {
    if ('text' in next) el.textContent = next.text;
    if ('cls' in next) el.className = classOf(next.cls);
    if ('disabled' in next) el.disabled = !!next.disabled;
  }
  return { el, update };
}
