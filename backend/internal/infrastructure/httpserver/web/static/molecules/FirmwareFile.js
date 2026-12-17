// FirmwareFile: a firmware file picked on this computer, on its way to a
// board: reading it, what can't go on the board, or what was read from it
// (board, file, chip, version, how it is installed) and the confirmation.
// Nothing reaches the board before Install.
//
// props: target (rules/firmware.js), state ({ stage: reading, error or
// confirm, name, size, up: what the service read, version, error }; the
// version typed in goes into it), onClose() (forgets the file and redraws),
// onInstall(button). update(props) is not needed: the page redraws it.

import { h } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { Note } from '../atoms/Note.js';
import { mb } from '../rules/formats.js';

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const note = (text, cls = '') => Note({ text, cls }).el;

export function FirmwareFile({ target: t, state: st, onClose, onInstall }) {
  const el = h('div', { class: `blk pad${st.stage === 'error' ? ' err' : ''}`, 'data-row': `file-${t.key}` });
  const done = { el, update: () => {} };
  if (st.stage === 'reading') {
    el.append(h('p', { class: 'txt', role: 'status' }, `Reading ${st.name} (${mb(st.size)} MB)…`), note('Nothing is sent to the board until you confirm.'));
    return done;
  }
  if (st.stage === 'error') {
    el.append(h('span', { class: 'nm wrap' }, `${st.name} can't go on ${t.name}`), h('p', { class: 'txt', role: 'alert' }, st.error),
      note('Nothing was sent to the board.'),
      h('div', { class: 'actions' },
        btn('Pick another file', () => { onClose(); document.querySelector(`#file-${CSS.escape(t.key)}`)?.click(); }, 'p', { 'data-k': `fa-${t.key}` }),
        btn('Close', () => onClose(), '', { 'data-k': `fx-${t.key}` })));
    return done;
  }
  const up = st.up;
  const wifi = up.via === 'wifi';
  const vId = `fv-${t.key}`;
  const facts = h('dl', { class: 'facts' },
    h('dt', {}, 'board'), h('dd', {}, t.about),
    h('dt', {}, 'file'), h('dd', {}, `${up.name} · ${mb(up.size)} MB · ${up.kind === 'app' ? 'app image' : 'full image'}`),
    h('dt', {}, 'chip'), h('dd', {}, up.chipChecked ? `${up.chip}, the same as the board's` : `${up.chip} (the board's chip isn't known here, so it isn't compared)`),
    h('dt', {}, 'version'), h('dd', {}, up.version ? `${up.version}, read from the file`
      : wifi ? h('span', {}, h('label', { for: vId, class: 'sr' }, 'Version the firmware reports'),
        h('input', { id: vId, type: 'text', value: st.version, placeholder: 'like 0.2.0-dev.5', maxlength: '23', autocomplete: 'off', spellcheck: 'false', 'data-k': vId,
          oninput: (e) => { st.version = e.currentTarget.value; } }))
        : 'not in the file'),
    h('dt', {}, 'how'), h('dd', {}, wifi
      ? 'Over Wi-Fi. The board downloads it over its encrypted connection, checks it and restarts into it. If it can\'t reach the deck afterwards, it goes back to the firmware it runs now.'
      : t.port ? 'Over USB, written at 0x0 through the cable: bootloader, partition table and app. Keep it plugged in; the screen stays dark until it restarts, then it pairs.'
        : 'Over USB, written at 0x0 through the cable. Keep it plugged in; the screen stays dark until it restarts.'));
  el.append(h('span', { class: 'eyebrow acc2' }, 'Install a firmware file'), h('span', { class: 'nm wrap' }, `Install ${up.name} on ${t.name}?`), facts);
  if (wifi && !up.version) {
    el.append(note('The file doesn\'t say its version. Type the one the firmware reports (AGENTS_DECK_VERSION when it was built), so the deck can tell when the board is back on it.'));
  }
  el.append(note('This file isn\'t checked against a release. Install it only if you built it or trust where it came from. The board still checks that the firmware is for it and arrived whole.', 'warn'));
  if (st.error) el.append(h('p', { class: 'note err', role: 'alert' }, st.error));
  el.append(h('div', { class: 'actions' },
    btn(wifi ? 'Install over Wi-Fi' : 'Install over USB', (e) => onInstall(e.currentTarget), 'p', { 'data-k': `fi-${t.key}` }),
    btn('Cancel', () => onClose(), '', { 'data-k': `fc-${t.key}` })));
  return done;
}
