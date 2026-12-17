// Chip: a status in a square (Up to date, Offline, Installing). icon is an
// icon's name, or 'dot' for a square dot.
//
// props: text, cls, icon, attrs. update(props) changes the text and classes.

import { h } from './dom.js';
import { icon } from './icon.js';

export function Chip(props) {
  const { text, cls = '', icon: ic = null, attrs = {} } = props;
  const mark = () => (ic === 'dot' ? h('i', { 'aria-hidden': 'true' }) : ic ? icon(ic, 12) : null);
  const el = h('span', { class: `chip ${cls}`.trim(), ...attrs }, mark(), text);
  function update(next) {
    if ('cls' in next) el.className = `chip ${next.cls || ''}`.trim();
    if ('text' in next) { el.lastChild.textContent = next.text; }
  }
  return { el, update };
}
