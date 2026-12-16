// TwoStepButton: a button that asks for a second click (it stops an agent,
// or moves it to another account). With no confirm text, one click runs it.
//
// props: label, confirm, cls, run() (a promise).

import { h } from './dom.js';

export function TwoStepButton({ label, confirm = '', cls = '', run }) {
  let armed = null;
  const el = h('button', { type: 'button', class: `btn sm ${cls}`.trim() }, label);
  el.addEventListener('click', async () => {
    if (confirm && !armed) {
      el.textContent = confirm;
      el.classList.add('armed');
      armed = setTimeout(() => { armed = null; el.textContent = label; el.classList.remove('armed'); }, 3000);
      return;
    }
    clearTimeout(armed); armed = null;
    el.disabled = true;
    await run();
    if (el.isConnected) { el.disabled = false; el.textContent = label; el.classList.remove('armed'); }
  });
  return { el, update: () => {} };
}
