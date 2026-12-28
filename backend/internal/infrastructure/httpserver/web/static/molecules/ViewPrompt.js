// ViewPrompt: the dialog that asks for another machine's view password
// before its deck is shown. It also says a wrong password (with the tries
// left) and that this machine is locked out (then there is no field, only
// Close).
//
// The password is read from the field once, when View is pressed, handed
// to onOpen and the field is emptied. It is never put in an attribute, the
// address, storage or a log.
//
// props:
//   machine   { name, color }: the machine to view
//   fingerprint  the start of its CA fingerprint, as on Machines ('' none)
//   problem   null, or { kind, text } (rules/view.js problemOf): 'wrong'
//             under the field; 'locked' in place of it; anything else
//             under the field too
//   lockedNote  the second line when locked out
//   here      "Mac" or "computer": where the password is not kept
//   busy      the check is under way: both buttons wait
//   onOpen(password), onCancel()
// Returns { el, focus() }.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { PasswordField } from '../atoms/PasswordField.js';

export function ViewPrompt({ machine: m, fingerprint = '', problem = null, lockedNote = '', here = 'computer', busy = false, onOpen, onCancel }) {
  const locked = problem?.kind === 'locked';
  const head = h('div', { class: 'vh' },
    MachineLetter({ name: m.name, color: m.color, size: 'lg' }).el,
    h('h2', { id: 'vdlg-t' }, `View ${m.name}`));
  let field = null;
  const open = () => {
    if (busy || !field) return;
    const password = field.take();
    if (password) onOpen(password);
  };
  let body;
  if (locked) {
    body = [
      h('span', { class: 'verr', role: 'alert' }, problem.text),
      lockedNote ? h('span', { class: 'note' }, lockedNote) : null,
      h('div', { class: 'actions end' }, Button({ text: 'Close', cls: 'vb', onClick: () => onCancel(), attrs: { 'data-k': 'view-cancel' } }).el),
    ];
  } else {
    field = PasswordField({
      id: 'vpw', label: `${m.name}'s view password`, error: problem?.text || '',
      note: `Asked every time. It is not kept on this ${here}.`, onEnter: open,
    });
    const cancel = Button({ text: 'Cancel', cls: 'vb', onClick: () => onCancel(), attrs: { 'data-k': 'view-cancel' } });
    const view = Button({ text: 'View', cls: 'vb p', onClick: open, attrs: { 'data-k': 'view-open', 'aria-busy': busy ? 'true' : null } });
    if (busy) { cancel.update({ disabled: true }); view.update({ disabled: true }); field.input.disabled = true; }
    body = [
      fingerprint ? h('span', { class: 'sub' }, `${fingerprint} · the start of ${m.name}'s fingerprint, the same as on Machines`) : null,
      field.el,
      h('div', { class: 'actions end' }, cancel.el, view.el),
    ];
  }
  const el = h('div', { class: 'vscrim', onkeydown: (e) => { if (e.key === 'Escape' && !busy) { e.stopPropagation(); onCancel(); } } },
    h('div', { class: 'vdlg', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'vdlg-t' }, head, ...body));
  const focus = () => (field ? field.input : el.querySelector('[data-k="view-cancel"]'))?.focus();
  return { el, focus };
}
