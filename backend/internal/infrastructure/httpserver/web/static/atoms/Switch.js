// Switch: on or off (a button with role switch). onChange(on, el) gets the
// new value and the switch itself, so the caller can mark it busy.
//
// props: label, on, onChange, disabled, key (data-k, for keeping the focus
// over a redraw; the label when not given). update(props) changes on and
// disabled.

import { h } from './dom.js';

export function Switch(props) {
  let p = { ...props };
  const el = h('button', {
    class: 'sw', type: 'button', role: 'switch', 'aria-checked': p.on ? 'true' : 'false', 'aria-label': p.label,
    disabled: p.disabled, 'data-k': p.key || p.label,
    onclick: (e) => p.onChange(!p.on, e.currentTarget),
  }, h('span', {}));
  function update(next) {
    p = { ...p, ...next };
    el.setAttribute('aria-checked', p.on ? 'true' : 'false');
    el.disabled = !!p.disabled;
  }
  return { el, update };
}
