// PromptBox: a text field joined to its button. Enter or the button sends
// the text; a second button (now) sends it another way, such as stopping
// the turn first.
//
// props: placeholder, go (the button's word), dark (on black: the prompt
// box; else on orange: your own answer), id, onSend(text, input), and now:
// { text, title, onSend(text, input) } or none. update(props) redraws the
// words and the buttons and keeps what is typed.

import { h } from '../atoms/dom.js';

export function PromptBox(props) {
  let p = props;
  const input = h('input', { type: 'text', placeholder: p.placeholder, maxlength: '4000', autocomplete: 'off', 'aria-label': p.placeholder, 'data-k': p.id });
  const send = (e, run) => { e?.preventDefault(); const text = input.value.trim(); if (text) run(text, input); };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') send(e, p.onSend); });
  const go = h('button', { type: 'button', class: 'go', 'data-k': 'pr-send', onclick: (e) => send(e, p.onSend) }, p.go);
  const nowBtn = () => h('button', { type: 'button', class: 'go now', 'data-k': 'pr-now', title: p.now.title, onclick: (e) => send(e, p.now.onSend) }, p.now.text);
  let now = p.now ? nowBtn() : null;
  const el = h('div', { class: `abown${p.dark ? ' dark' : ''}` }, input, go, now);
  function update(next) {
    p = next;
    input.placeholder = p.placeholder;
    input.setAttribute('aria-label', p.placeholder);
    input.setAttribute('data-k', p.id);
    el.className = `abown${p.dark ? ' dark' : ''}`;
    go.textContent = p.go;
    const fresh = p.now ? nowBtn() : null;
    if (now) now.replaceWith(...(fresh ? [fresh] : [])); else if (fresh) el.append(fresh);
    now = fresh;
  }
  return { el, update };
}
