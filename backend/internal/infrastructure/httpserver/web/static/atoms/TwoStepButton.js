// TwoStepButton: a button that asks for a second click (it stops an agent,
// or moves it to another account). With no confirm text, one click runs it.
//
// props: label, confirm, cls, run() (a promise). update(props) takes new
// ones; a button waiting for its second click keeps waiting.

import { h } from './dom.js';

export function TwoStepButton(props) {
  let p = { confirm: '', cls: '', ...props };
  let armed = null;
  const el = h('button', { type: 'button', class: `btn sm ${p.cls}`.trim() }, p.label);
  const disarm = () => { el.textContent = p.label; el.classList.remove('armed'); };
  el.addEventListener('click', async () => {
    if (p.confirm && !armed) {
      el.textContent = p.confirm;
      el.classList.add('armed');
      armed = setTimeout(() => { armed = null; disarm(); }, 3000);
      return;
    }
    clearTimeout(armed); armed = null;
    el.disabled = true;
    await p.run();
    if (el.isConnected) { el.disabled = false; disarm(); }
  });
  function update(next) {
    p = { confirm: '', cls: '', ...next };
    el.className = `btn sm ${p.cls}`.trim();
    if (armed) { el.classList.add('armed'); el.textContent = p.confirm || p.label; } else el.textContent = p.label;
  }
  return { el, update };
}
