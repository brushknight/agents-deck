// WifiForm: another Wi-Fi for one board: the network's name and its
// password, sent over the cable or Bluetooth link the board is on now.
//
// props: device, ssid (the name it starts with), onCancel(),
// onSend(ssid, password): sends it; a problem it throws shows under the
// fields and Send works again. update(props) is not needed: the page
// redraws it.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';

const btn = (text, onClick, cls = '') => Button({ text, onClick, cls }).el;

export function WifiForm({ device: d, ssid, onCancel, onSend }) {
  const ssidId = `ssid-${d.id}`, pwId = `pw-${d.id}`;
  const err = h('p', { class: 'sub err', role: 'alert' });
  const el = h('div', { class: 'blk pad' },
    h('div', { class: 'fields' },
      h('div', { class: 'field' }, h('label', { for: ssidId }, 'Network name'), h('input', { id: ssidId, type: 'text', autocomplete: 'off', value: ssid, 'data-k': ssidId })),
      h('div', { class: 'field' }, h('label', { for: pwId }, 'Password'), h('input', { id: pwId, type: 'password', autocomplete: 'new-password', 'data-k': pwId }))),
    err,
    h('div', { class: 'actions' },
      h('span', { class: 'sub' }, `Sent over ${d.connection === 'bluetooth' ? 'the Bluetooth link' : 'the USB cable'}. The password is never kept on this computer.`),
      h('div', { class: 'r' },
        btn('Cancel', () => onCancel()),
        btn('Send', async (e) => {
          err.textContent = '';
          const b = e.currentTarget;
          b.disabled = true;
          try {
            await onSend(document.querySelector(`#${CSS.escape(ssidId)}`).value.trim(), document.querySelector(`#${CSS.escape(pwId)}`).value);
          } catch (ex) {
            err.textContent = ex.message;
            if (b.isConnected) b.disabled = false;
          }
        }, 'p'))));
  return { el, update: () => {} };
}
