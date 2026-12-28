// ViewPasswordCard: "Let other machines view this one", on the Machines
// page. Off (how every machine starts) with Set a password; on, with
// Change password and Turn off; then whether viewing is locked for every
// machine, who views this machine now (End) and who is locked out.
//
// Its fields, by what is asked (form):
//   'set'     the first password: the new one, twice
//   'change'  the current one, then the new one twice; Forgot it? goes to
//   'reset'   a new one twice, without the current one
//   'off'     the current one, to turn viewing off
// Every field is read once, when the button is pressed, and emptied.
//
// props:
//   status    { set, since, first, firstBy, reset, resetBy } (GET /admin/v1/machines
//             viewPassword); null: this machine keeps no view password, and
//             the card isn't drawn
//   viewers   rules/view.js viewersOf rows
//   colorOf(name)  a machine's colour number; awayOf(name)
//   here      "Mac" or "machine"
//   readOnly  a view is on screen: nothing here can be pressed
//   form      '' or what the fields ask; problem: what the service refused
//   onForm(form), onSet(password, button, current), onReset(password,
//   button), onOff(current, button), onEnd(name, button)
//   check(form, { current, first, again })  rules/view.js passwordFormProblem
// Returns { el } or { el: null }.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Chip } from '../atoms/Chip.js';
import { PasswordField } from '../atoms/PasswordField.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { sinceDay, marksText, PASSWORD_NOTES } from '../rules/view.js';

const GO = { set: 'Turn on', change: 'Change', reset: 'Reset password', off: 'Turn off' };

export function ViewPasswordCard({ status, viewers = [], colorOf, awayOf, here = 'machine', readOnly = false, form = '', problem = '', onForm, onSet, onReset, onOff, onEnd, check }) {
  if (!status) return { el: null };
  const btn = (text, k, onClick, cls = '') => {
    const b = Button({ text, cls, onClick, attrs: { 'data-k': k } });
    if (readOnly) b.update({ disabled: true });
    return b.el;
  };
  const row = (title, meta, right, pic) => SettingRow({ title, meta, right, pic, cls: 'fixr' }).el;
  const rows = [];
  const marks = marksText(status);
  if (form) {
    const note = h('span', { class: `txt dim${problem ? ' err' : ''}`, role: problem ? 'alert' : null }, problem || PASSWORD_NOTES[form]);
    const asks = { current: form === 'change' || form === 'off', fresh: form !== 'off' };
    let current, first, again, go;
    const submit = (b) => {
      const why = check(form, { current: current?.value() || '', first: first?.value() || '', again: again?.value() || '' });
      if (why) { note.textContent = why; note.classList.add('err'); note.setAttribute('role', 'alert'); return; }
      again?.clear();
      const [was, now] = [current?.take() || '', first?.take() || ''];
      if (form === 'off') onOff(was, b || go);
      else if (form === 'reset') onReset(now, b || go);
      else onSet(now, b || go, was);
    };
    if (asks.current) current = PasswordField({ id: 'vp0', label: 'Current password', autocomplete: 'current-password', onEnter: () => (first ? first.input.focus() : submit()) });
    if (asks.fresh) {
      first = PasswordField({ id: 'vp1', label: form === 'set' ? 'View password' : 'New password', autocomplete: 'new-password', onEnter: () => again.input.focus() });
      again = PasswordField({ id: 'vp2', label: 'Once more', autocomplete: 'new-password', onEnter: () => submit() });
    }
    go = btn(GO[form], 'vp-on', (e) => submit(e.currentTarget), 'p');
    rows.push(h('div', { class: 'fields' }, current?.el, first?.el, again?.el),
      h('div', { class: 'row fixr' }, h('div', { class: 'grow' }, note),
        h('div', { class: 'r' },
          form === 'change' ? btn('Forgot it?', 'vp-forgot', () => onForm('reset')) : null,
          btn('Cancel', 'vp-cancel', () => onForm('')), go)));
  } else if (status.set) {
    const since = sinceDay(status.since);

    rows.push(row('Viewing is on', `${since ? `On since ${since}. ` : ''}${marks ? `${marks} ` : ''}Other machines enter this password every time and see this ${here} read-only.`,
      [btn('Change password', 'vp-change', () => onForm('change')), btn('Turn off', 'vp-off', () => onForm('off'))]));
  } else {
    rows.push(row('Viewing is off', `${marks ? `${marks} ` : ''}No other machine can view this one. Set a view password to turn it on, here or with agentctl machines view-password set.`,
      btn('Set a password', 'vp-set', () => onForm('set'))));
  }
  if (!form) {
    for (const v of viewers) {
      if (v.kind === 'all') { rows.push(row(v.title, v.sub, Chip({ text: 'Locked', cls: 'bad' }).el)); continue; }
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
