// LogView: the last lines of the service's log; a line about a problem
// shows in red.
//
// props: lines (strings). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';

const PROBLEM = /error|fail|stopped answering|refused/i;

export function LogView(props) {
  const el = h('ul', { class: 'log', 'aria-label': 'The last lines of the log' });
  function update({ lines = [] }) {
    put(el, lines.map((l) => h('li', { class: PROBLEM.test(l) ? 'em' : '' }, l)));
  }
  update(props);
  return { el, update };
}
