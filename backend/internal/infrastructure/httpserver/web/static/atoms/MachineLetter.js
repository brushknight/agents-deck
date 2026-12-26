// MachineLetter: the machine an agent runs on, as its letter in the
// machine's colour (the colour the service gives it: the same on every
// machine and screen). Grey while the machine is out of reach.
//
// props: name (the machine), color (0 to 7, its machineColor or color),
//   off (it is out of reach), size ('' on a tile, 'sm' in a line, 'lg' on
//   the Machines page), title (what a pointer over it says; '' for none).
// Returns { el }. The colour goes through element.style, which the
// dashboard's CSP allows.

import { h } from './dom.js';
import { letterOf } from '../rules/machines.js';
import { MACHINE_COLORS } from '../art/colors.js';

export function MachineLetter({ name, color = 0, off = false, size = '', title = '' }) {
  const el = h('span', { class: `mnl${size ? ` ${size}` : ''}${off ? ' off' : ''}`, 'aria-hidden': 'true', title: title || null }, letterOf(name));
  if (!off) el.style.setProperty('background', MACHINE_COLORS[color] || MACHINE_COLORS[0]);
  return { el };
}
