// BluetoothAddFlow: adding a board over Bluetooth, step by step, from the
// job's events: connecting, the code typed in the computer's own window,
// checking with the board, added; or what went wrong and Try again.
//
// props: board ({ id, name }), job, onCancel(button), onRetry(button),
// onClose(). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Note } from '../atoms/Note.js';

const ADD_STEPS = [
  ['connect', 'Connect to the board'],
  ['passkey', 'Type the code from the board'],
  ['connected', 'Paired: checking with the board'],
  ['done', 'Added'],
];

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const note = (text) => Note({ text }).el;

export function BluetoothAddFlow(props) {
  const el = h('div', {});
  function update({ board: b, job: j, onCancel, onRetry, onClose }) {
    const title = { running: `Adding ${b.name}`, done: `Added ${b.name}`, cancelled: `Stopped adding ${b.name}` }[j.state] || `Couldn't add ${b.name}`;
    el.className = `blk pad${j.state === 'failed' ? ' err' : ''}`;
    el.setAttribute('data-row', `bt-${b.id}`);
    const kids = [h('span', { class: 'eyebrow acc2' }, title)];
    if (j.state === 'running') {
      if (j.stage === 'passkey') {
        kids.push(h('p', { class: 'passkey', role: 'status' }, 'Type the code shown on the board into the window this computer opens.'),
          note('The board shows a 6-digit code and its name. The window is the computer\'s own: this page never sees the code.'));
      } else {
        kids.push(h('p', { class: 'txt', role: 'status' }, j.message || 'Connecting…'));
      }
      const at = ADD_STEPS.findIndex(([k]) => k === j.stage);
      const list = h('ol', { class: 'list', 'aria-label': 'Steps' });
      ADD_STEPS.forEach(([, text], i) => {
        const st = i < at ? '' : i === at ? 'cur' : 'todo';
        list.append(h('li', { class: st }, h('i', { 'aria-hidden': 'true' }), text, st === 'cur' ? h('span', { class: 'sr' }, '(now)') : null));
      });
      kids.push(list, h('div', { class: 'actions' },
        btn('Cancel', (e) => onCancel(e.currentTarget), '', { 'data-k': `btc-${b.id}` })));
    } else if (j.state === 'done') {
      kids.push(h('p', { class: 'txt', role: 'status' }, j.message || `${b.name} is one of your boards now.`),
        h('div', { class: 'actions' }, btn('Done', () => onClose(), 'p', { 'data-k': `btd-${b.id}` })));
    } else {
      kids.push(h('p', { class: 'txt', role: 'alert' }, j.state === 'cancelled' ? 'Stopped. Nothing was added.' : (j.error || j.message || 'It didn\'t work.')),
        note('Bring the board close, check that it still shows its name in setup, and try again. If it was paired with this computer before, remove it in System Settings, Bluetooth first.'),
        h('div', { class: 'actions' },
          btn('Try again', (e) => onRetry(e.currentTarget), 'p', { 'data-k': `btr-${b.id}` }),
          btn('Close', () => onClose(), '', { 'data-k': `btx-${b.id}` })));
    }
    put(el, ...kids);
  }
  update(props);
  return { el, update };
}
