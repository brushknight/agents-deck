// ViewBanner: the line over every page that says whose deck is on screen,
// or that another machine is looking at this one.
//
//   'viewing'  "Viewing garage · read-only · 14 min left", with Leave view
//   'away'     the machine viewed went out of reach: what was read last
//              stays, grey, until the view ends or you leave it
//   'viewed'   another machine views this one, with End
//
// props: kind, machine { name, color }, left ("14 min left"), since (a
//   time, "10:07"), word (the service's word for out of reach), here
//   ("Mac" or "machine"), onLeave() or onEnd(button).
// Returns { el }.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { MACHINE_COLORS } from '../art/colors.js';

export function ViewBanner({ kind, machine: m, left = '', since = '', word = 'out of reach', here = 'machine', onLeave, onEnd }) {
  const away = kind === 'away';
  const letter = MachineLetter({ name: m.name, color: m.color, off: away, size: 'sm' }).el;
  let text, button;
  if (kind === 'viewed') {
    text = [h('b', {}, m.name), ` is viewing this ${here}${since ? `, since ${since}` : ''} `, h('span', { class: 'vwhy' }, '· read-only')];
    button = Button({ text: 'End', cls: 'xs', attrs: { 'data-k': `view-end:${m.name}` }, onClick: (e) => onEnd(e.currentTarget) }).el;
  } else if (away) {
    text = [h('b', {}, `${m.name} is ${word}`), `${since ? ` since ${since}` : ''} · Showing what was read last. `,
      left ? h('span', { class: 'vwhy' }, `The view ends in ${left.replace(' left', '')}.`) : null];
    button = Button({ text: 'Leave view', cls: 'xs', attrs: { 'data-k': 'view-leave' }, onClick: () => onLeave() }).el;
  } else {
    text = ['Viewing ', h('b', {}, m.name), ` · read-only${left ? ` · ${left}` : ''} `, h('span', { class: 'vwhy' }, '· Controls are off here. Leave the view to act.')];
    button = Button({ text: 'Leave view', cls: 'xs', attrs: { 'data-k': 'view-leave' }, onClick: () => onLeave() }).el;
  }
  button.classList.remove('sm');
  const el = h('div', { class: `vbanner ${away ? 'grey' : 'm'}`, role: 'status', 'data-machine': m.name }, letter, h('span', { class: 'vtx' }, text), button);
  if (!away) el.style.setProperty('--mc', MACHINE_COLORS[m.color] || MACHINE_COLORS[0]);
  return { el };
}
