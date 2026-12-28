// ViewSwitcher: "Viewing", at the top of the menu: which machine's deck is
// on screen, and the list to pick another from. A machine that can be
// viewed has a lock (it asks for its password); one that can't says why in
// its row: out of reach, viewing off (with how to turn it on), needs an
// update, locked out until a time.
//
// Every name and word of another machine goes in as text.
//
// props:
//   rows     rules/view.js rowsOf: this machine first
//   open     the list is open
//   hint     the machine whose "viewing is off" hint shows ('' none)
//   foot, offHint(name), offCommand   the list's words (rules/view.js)
//   onToggle(), onPick(row)   a press on the button; on a row that isn't
//            disabled (this machine's row leaves a view)
// Returns { el, menu, pick }: el is the button with its label, for the
// menu's slot; menu is the open list (null when closed), which the page
// puts over the pages, since the menu on the left clips what is wider
// than it; pick is the button, to place the list under.

import { h } from '../atoms/dom.js';
import { icon } from '../atoms/icon.js';
import { MachineLetter } from '../atoms/MachineLetter.js';

export function ViewSwitcher({ rows = [], open = false, foot = '', offHint, offCommand = '', onToggle, onPick }) {
  const cur = rows.find((r) => r.on) || rows[0] || { name: '', title: '', sub: '' };
  const letter = (r, size) => MachineLetter({ name: r.name, color: r.color, off: r.kind === 'away', size }).el;
  const pick = h('button', {
    type: 'button', class: `pick${cur.kind === 'away' ? ' away' : ''}`, 'aria-haspopup': 'listbox', 'aria-expanded': open ? 'true' : 'false', 'data-k': 'view-pick',
    onclick: (e) => { e.stopPropagation(); onToggle(); },
  },
  letter(cur, ''),
  h('span', { class: 'nm' }, h('b', {}, cur.name), h('span', { class: 'nt' }, cur.note || '')),
  h('span', { class: 'car' }, icon('down', 12, 2)));

  const right = (r) => {
    if (r.on) return h('span', { class: 'ck', 'aria-hidden': 'true' }, '✓');
    if (r.tag) return h('span', { class: `vst${r.bad ? ' bad' : ''}` }, r.tag);
    if (r.kind === 'open') return h('span', { class: 'vlock', title: 'asks for its password', role: 'img', 'aria-label': 'asks for its password' }, icon('lock', 14, 1.8));
    return null;
  };
  const option = (r) => [
    h('button', {
      type: 'button', class: `opt${r.on ? ' on' : ''}`, role: 'option', 'aria-selected': r.on ? 'true' : 'false', disabled: r.disabled, 'data-k': `view:${r.name}`,
      onclick: (e) => { e.stopPropagation(); onPick(r); },
    }, letter(r, ''), h('span', { class: 'grow' }, h('span', {}, r.title), h('span', { class: 'sub' }, r.sub)), right(r)),
    r.kind === 'off' && offHint ? h('div', { class: 'vhint' }, h('span', {}, offHint(r.name)),
      h('span', { class: 'term inl' }, h('span', { class: 'p' }, '$'), `\u00a0${offCommand}`)) : null,
  ];
  const menu = open ? h('div', { class: 'vmenu', role: 'listbox', 'aria-label': 'View the deck as' },
    rows.flatMap(option), h('div', { class: 'foot2' }, foot)) : null;
  const el = h('div', { class: 'vswin' }, h('span', { class: 'lbl' }, 'Viewing'), pick);
  return { el, menu, pick };
}
