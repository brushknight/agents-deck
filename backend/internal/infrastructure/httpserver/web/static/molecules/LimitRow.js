// LimitRow: one window of an account's usage (the 5 hours, the week, a
// model's week): its name, a meter, how much is used and when it resets.
//
// props: limits (the account's), window, ticks (the meter's cells).
// update(props) draws the row again from new props.

import { h, put } from '../atoms/dom.js';
import { cap } from '../rules/words.js';
import { whenText } from '../rules/time.js';

function limitLabel(l, w) {
  if (w.model) return `${cap(w.model)} · week`;
  if (l.tool === 'claude' && w.id === 'seven_day') return 'all models · week';
  return w.label;
}
function meterEl(used, level, n) {
  const m = h('span', { class: `umeter ${level}`, 'aria-hidden': 'true' });
  const lit = Math.round((Math.min(used, 100) / 100) * n);
  for (let i = 0; i < n; i++) m.append(h('i', { class: i < lit ? 'on' : null }));
  return m;
}
export function LimitRow(props) {
  const el = h('div', {});
  function update({ limits: l, window: w, ticks: n = 10 }) {
    const out = w.level === 'out' && !w.reset;
    el.className = `urow ${w.reset ? 'reset' : w.level}`;
    put(el,
      h('span', { class: 'k' }, limitLabel(l, w)),
      meterEl(w.reset ? 0 : w.used, w.level, n),
      h('span', { class: 'p' }, w.reset ? '–' : out ? 'out' : `${w.used}%`),
      h('span', { class: 't' }, w.resetsAt ? `${w.reset ? 'reset ' : ''}${whenText(w.resetsAt)}` : ''));
  }
  update(props);
  return { el, update };
}
