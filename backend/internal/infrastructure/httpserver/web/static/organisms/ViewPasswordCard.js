// ViewPasswordCard: "Let other machines view this one", on the Machines
// page. Off (how every machine starts) with Set a password; the two
// fields to turn it on or change it; on, with Change password and Turn
// off; then who views this machine now (End) and who is locked out.
//
// The two fields are read once, when Turn on is pressed, and emptied.
//
// props:
//   status    { set, since } (GET /admin/v1/machines viewPassword); null:
//             this machine keeps no view password, and the card isn't drawn
//   viewers   rules/view.js viewersOf rows
//   colorOf(name)  a machine's colour number; awayOf(name)
//   here      "Mac" or "machine"
//   readOnly  a view is on screen: nothing here can be pressed
//   form      the fields are open; problem: why they can't be used ('' ok)
//   onForm(open), onSet(password, button), onOff(), onEnd(name, button)
//   check(first, again)  rules/view.js passwordProblem
// Returns { el } or { el: null }.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { TwoStepButton } from '../atoms/TwoStepButton.js';
import { PasswordField } from '../atoms/PasswordField.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { sinceDay, PASSWORD_NOTE } from '../rules/view.js';

export function ViewPasswordCard({ status, viewers = [], colorOf, awayOf, here = 'machine', readOnly = false, form = false, problem = '', onForm, onSet, onOff, onEnd, check }) {
  if (!status) return { el: null };
  const btn = (text, k, onClick, cls = '') => {
    const b = Button({ text, cls, onClick, attrs: { 'data-k': k } });
    if (readOnly) b.update({ disabled: true });
    return b.el;
  };
  const row = (title, meta, right, pic) => SettingRow({ title, meta, right, pic, cls: 'fixr' }).el;
  const rows = [];
  if (form) {
    const note = h('span', { class: `txt dim${problem ? ' err' : ''}`, role: problem ? 'alert' : null }, problem || PASSWORD_NOTE);
    let first, again, turnOn;
    const submit = (b) => {
      const why = check(first.value(), again.value());
      if (why) { note.textContent = why; note.classList.add('err'); note.setAttribute('role', 'alert'); return; }
      again.clear();
      onSet(first.take(), b || turnOn);
    };
    first = PasswordField({ id: 'vp1', label: 'View password', autocomplete: 'new-password', onEnter: () => again.input.focus() });
    again = PasswordField({ id: 'vp2', label: 'Once more', autocomplete: 'new-password', onEnter: () => submit() });
    turnOn = btn(status.set ? 'Change' : 'Turn on', 'vp-on', (e) => submit(e.currentTarget), 'p');
    rows.push(h('div', { class: 'fields' }, first.el, again.el),
      h('div', { class: 'row fixr' }, h('div', { class: 'grow' }, note),
        h('div', { class: 'r' }, btn('Cancel', 'vp-cancel', () => onForm(false)), turnOn)));
  } else if (status.set) {
    const since = sinceDay(status.since);
    const off = TwoStepButton({ label: 'Turn off', confirm: 'Really turn off?', run: () => onOff() });
    off.el.setAttribute('data-k', 'vp-off');
    if (readOnly) off.el.disabled = true;
    rows.push(row('Viewing is on', `${since ? `On since ${since}. ` : ''}Other machines enter this password every time and see this ${here} read-only.`,
      [btn('Change password', 'vp-change', () => onForm(true)), off.el]));
  } else {
    rows.push(row('Viewing is off', 'No other machine can view this one. Set a view password to turn it on, here or with agentctl machines view-password set.',
      btn('Set a password', 'vp-set', () => onForm(true))));
  }
  if (!form) {
    for (const v of viewers) {
      const pic = h('span', { class: 'ico mnico' }, MachineLetter({ name: v.name, color: colorOf(v.name), off: v.kind === 'locked' && awayOf(v.name), size: 'lg' }).el);
      rows.push(v.kind === 'viewing'
        ? row(v.title, v.sub, btn('End', `vp-end:${v.name}`, (e) => onEnd(v.name, e.currentTarget)), pic)
        : row(v.title, v.sub, Chip({ text: 'Locked out', cls: 'bad' }).el, pic));
    }
  }
  const el = Section({
    title: 'Let other machines view this one', meta: 'always behind a password',
    content: [Block({ rows, cls: form ? 'fit mnform' : '' }).el],
  }).el;
  el.setAttribute('data-sec', 'view password');
  return { el };
}
