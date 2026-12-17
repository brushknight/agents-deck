// ChoiceGroup: a few choices side by side, one picked (a radio group: the
// arrow keys move and pick). onChange(value) runs when another is picked.
//
// props: label, options ([{ value, text, icon, iconOnly, title, disabled }]),
// current, onChange, cls, disabled, key (data-k prefix; the label when not
// given). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';

export function ChoiceGroup(props) {
  let p = { ...props };
  const el = h('div', { class: `seg ${p.cls || ''}`.trim(), role: 'radiogroup', 'aria-label': p.label });
  function draw() {
    const { label, options, current, onChange, disabled, key } = p;
    put(el, options.map((o) => {
      const on = o.value === current;
      return h('button', {
        type: 'button', role: 'radio', 'aria-checked': on ? 'true' : 'false', tabindex: on ? '0' : '-1',
        disabled: disabled || o.disabled, title: o.title, 'data-k': `${key || label}:${o.value}`,
        onclick: () => { if (!on) onChange(o.value); },
        onkeydown: (e) => radioKeys(e, el, onChange, options),
      }, o.icon ? icon(o.icon, 13) : null, o.iconOnly ? h('span', { class: 'sr' }, o.text) : o.text);
    }));
    if (!options.some((o) => o.value === current) && el.firstChild) el.firstChild.tabIndex = 0;
  }
  function update(next) {
    p = { ...p, ...next };
    el.className = `seg ${p.cls || ''}`.trim();
    el.setAttribute('aria-label', p.label);
    draw();
  }
  draw();
  return { el, update };
}

// radioKeys: the arrow keys in a radio group move to the next choice and
// pick it (onChange with its value, or a click when there are no options).
export function radioKeys(e, group, onChange, options) {
  const keys = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 };
  if (!(e.key in keys)) return;
  e.preventDefault();
  const items = [...group.querySelectorAll('[role="radio"]')];
  const i = items.indexOf(e.currentTarget);
  const n = (i + keys[e.key] + items.length) % items.length;
  items[n].focus();
  if (options) onChange(options[n].value);
  else items[n].click();
}
