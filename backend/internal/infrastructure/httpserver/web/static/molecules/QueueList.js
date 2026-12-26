// QueueList: the prompts queued for an agent, one line each ("+2 queued ·
// “then open a PR” cancel"). They go in one at a time, as each turn ends.
// While the CPU guard holds the queue, a line says so, with Send now.
//
// props: onCancel(item) resolves to true when the prompt was sent already;
// onRelease() sends the held queue now and resolves once asked (Send now is
// busy until then); onNote(text, bad) says what happened.
// update({ items, held, machine }).

import { h, put } from '../atoms/dom.js';
import { ago } from '../rules/time.js';

// who queued a prompt, from the user's side.
function queuedBy(by) {
  if (!by || by === 'local') return 'from this computer';
  if (by === 'web') return 'from the browser';
  if (by.startsWith('mcp:')) return `from ${by.slice(4)} over MCP`;
  return `from ${by}`;
}

export function QueueList({ onCancel, onRelease, onNote }) {
  const el = h('div', { class: 'abq', 'data-sec': 'queued' });
  const cancel = async (b, it) => {
    b.disabled = true;
    try {
      const gone = await onCancel(it);
      onNote(gone ? 'It was sent already' : 'Cancelled: it won\'t be sent');
    } catch (ex) { onNote(ex.message, true); }
    if (b.isConnected) b.disabled = false;
  };
  const release = async (b) => {
    b.disabled = true;
    b.setAttribute('aria-busy', 'true');
    try {
      await onRelease();
    } finally {
      if (b.isConnected) { b.disabled = false; b.removeAttribute('aria-busy'); }
    }
  };
  const update = ({ items = [], held = false, machine = 'computer' }) => {
    const hold = held && items.length > 0;
    put(el, hold ? h('div', { class: 'abqd abheld' }, h('span', { class: 'k2' }, 'Held'), h('span', { class: 'qt' }, `the ${machine} is busy: they wait until it is calm`),
      h('button', { type: 'button', class: 'abu', 'data-k': 'cpu-release-queue', onclick: (e) => release(e.currentTarget) }, 'Send now →')) : null,
    items.map((it, i) => h('div', { class: 'abqd qitem' }, h('span', { class: 'k2' }, i === 0 ? `+${items.length}` : `${i + 1}.`),
      h('span', { class: 'qt', title: `${it.text}\n${i === 0 ? 'next' : `${i + 1}.`} · ${queuedBy(it.by)} · ${ago(it.queuedAt)}` }, i === 0 ? `queued · “${it.text}”` : `“${it.text}”`),
      h('button', { type: 'button', class: 'abu', 'aria-label': `Cancel the queued prompt: ${it.text.slice(0, 60)}`, 'data-k': `qcancel-${it.id}`, onclick: (e) => cancel(e.currentTarget, it) }, 'cancel'))));
  };
  return { el, update };
}
