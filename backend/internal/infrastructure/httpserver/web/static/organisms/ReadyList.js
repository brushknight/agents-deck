// ReadyList: Home's "Ready for you": an update, a board that wants to join,
// a new USB port, board firmware, an egg ready to hatch, Telegram holding
// messages. How many, or "all up to date".
//
// props: rows (the rows: ReadyRow elements and cards). update(props) draws
// it again.

import { h, put } from '../atoms/dom.js';

export function ReadyList(props) {
  const el = h('section', { class: 'sec', id: 'ready' });
  function update({ rows }) {
    put(el, h('div', { class: 'rule' }, h('h2', {}, 'Ready for you'), h('span', { class: 'm' }, rows.length ? String(rows.length) : 'all up to date')),
      rows.length ? h('div', { class: 'qlist' }, rows) : null);
  }
  update(props);
  return { el, update };
}
