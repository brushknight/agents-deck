// PromptBox: a text field joined to its button. Enter or the button sends
// the text; a second button (now) sends it another way, such as stopping
// the turn first.
//
// props: placeholder, go (the button's word), dark (on black: the prompt
// box; else on orange: your own answer), id, onSend(text, input), and now:
// { text, title, onSend(text, input) } or none.

import { h } from '../atoms/dom.js';

export function PromptBox({ placeholder, go, dark = false, id, onSend, now = null }) {
  const input = h('input', { type: 'text', placeholder, maxlength: '4000', autocomplete: 'off', 'aria-label': placeholder, 'data-k': id });
  const send = (e, run = onSend) => { e?.preventDefault(); const text = input.value.trim(); if (text) run(text, input); };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') send(e); });
  const el = h('div', { class: `abown${dark ? ' dark' : ''}` }, input, h('button', { type: 'button', class: 'go', 'data-k': 'pr-send', onclick: (e) => send(e) }, go),
    now ? h('button', { type: 'button', class: 'go now', 'data-k': 'pr-now', title: now.title, onclick: (e) => send(e, now.onSend) }, now.text) : null);
  return { el, update: () => {} };
}
