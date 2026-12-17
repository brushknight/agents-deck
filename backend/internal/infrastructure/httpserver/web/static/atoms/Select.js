// Select: a choice in a list (a styled select); size 'sm' for the small one.
// empty: a first option for no choice yet ("Add to…").
//
// props: label (aria-label), options [{value, text}], current, onChange(value),
// key (data-k), disabled, empty, size. update(props) changes current and
// disabled.

import { h } from './dom.js';

export function Select(props) {
  const { label, options, current, onChange, key, disabled, empty, size } = props;
  const el = h('select', { class: `pick${size ? ` ${size}` : ''}`, 'aria-label': label, 'data-k': key, disabled, onchange: (e) => onChange(e.target.value) },
    empty ? h('option', { value: '', selected: !current }, empty) : null,
    ...options.map((o) => h('option', { value: o.value, selected: o.value === current }, o.text)));
  function update(next) {
    if ('current' in next) el.value = next.current;
    if ('disabled' in next) el.disabled = !!next.disabled;
  }
  return { el, update };
}
