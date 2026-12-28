// PasswordField: one password field with its label, the note under it and
// what is wrong with it. What is typed stays in the field: nothing here
// keeps it, logs it or writes it anywhere. take() hands it over once and
// empties the field.
//
// props: id, label, note, error ('' for none), autocomplete ('off', or
//   'new-password' for a password being set), onEnter(), onInput().
// Returns { el, input, value(), take(), clear() }.

import { h } from './dom.js';

export function PasswordField({ id, label, note = '', error = '', autocomplete = 'off', onEnter, onInput }) {
  const input = h('input', {
    id, type: 'password', autocomplete, spellcheck: 'false', autocapitalize: 'off', 'data-k': id,
    class: error ? 'bad' : null, 'aria-describedby': error ? `${id}-e` : null, 'aria-invalid': error ? 'true' : null,
    onkeydown: (e) => { if (e.key === 'Enter' && onEnter) { e.preventDefault(); onEnter(); } },
    oninput: () => { if (onInput) onInput(); },
  });
  const el = h('div', { class: 'field' },
    h('label', { for: id }, label),
    input,
    error ? h('span', { class: 'verr', id: `${id}-e`, role: 'alert' }, error) : null,
    note ? h('span', { class: 'note' }, note) : null);
  const clear = () => { input.value = ''; };
  const take = () => { const v = input.value || ''; clear(); return v; };
  return { el, input, value: () => input.value || '', take, clear };
}
