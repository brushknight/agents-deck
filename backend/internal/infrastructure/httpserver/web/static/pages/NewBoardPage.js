// NewBoardPage: setting up a board on a USB port (#new-board/<port>): is it
// yours, then a look at the board, which board it is, and installing the
// firmware (a release, a build made on this computer, or a file of your own).
//
// It draws into its section's body (el, in settings.html); heading is the
// section's title and steps its SetupSteps. The page (pages/app.js) passes
// what it read and the commands:
//   nb          the flow: { port, step, choice, identity, error, looking, job }
//   nbNow()     the flow open now (another port may have started one)
//   ports       GET /admin/v1/ports
//   files       target key -> a firmware file on its way (FirmwareFile's state)
//   identify()            looks at the board on the port
//   register(port, button)  says the port is yours, then looks at the board
//   install(button, offer)  installs the offer picked (or nb.choice)
//   portAction(port, action, body, button, done)  forget...
//   reloadPorts()         reads the ports again and draws
//   onFile(target, file), installFile(target, state, button), closeFile(key)
//   go(address), redraw(force)
//   force       redraw even while you type in it
// update(props) draws it with new ones.

import { h, swap } from '../atoms/dom.js';
import { ico } from '../atoms/icon.js';
import { Button } from '../atoms/Button.js';
import { Note } from '../atoms/Note.js';
import { BoardScreen, thumb } from '../atoms/BoardScreen.js';
import { radioKeys } from '../molecules/ChoiceGroup.js';
import { SettingRow } from '../molecules/SettingRow.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { ErrorBox } from '../molecules/ErrorBox.js';
import { BootHelp } from '../molecules/BootHelp.js';
import { FileButton } from '../molecules/FileButton.js';
import { FirmwareFile } from '../molecules/FirmwareFile.js';
import { boardOf, portWords } from '../rules/boards.js';
import { deviceFileTarget, portFileTarget, firmwareOffers } from '../rules/firmware.js';
import { cap } from '../rules/words.js';

const btn = (text, onClick, cls = '', attrs = {}) => Button({ text, onClick, cls, attrs }).el;
const link = (text, href, cls = '', attrs = {}) => Button({ text, href, cls, attrs }).el;
const sec = (title, meta, more, ...content) => Section({ title, meta, more, content }).el;
const blk = (...rows) => Block({ rows }).el;
const row = (title, meta, right, opts = {}) => SettingRow({ title, meta, right, ...opts }).el;
const note = (text, cls = '') => Note({ text, cls }).el;
const errorBox = (message, onRetry) => ErrorBox({ message, onRetry }).el;
const screen = (board, size = '') => BoardScreen({ board, size }).el;

// boardCards: the boards that fit the chip, one picked (a radio group).
function boardCards(list, chosen, onPick) {
  const group = h('div', { class: 'cards', role: 'radiogroup', 'aria-label': 'Which board is it?' });
  list.forEach((b, i) => {
    const on = b.board === chosen;
    const spec = [b.flash_size ? `${Math.round(b.flash_size / 1048576)} MB` : null, b.wifi ? 'Wi-Fi' : 'USB only',
      b.source === 'local' ? `${b.version} built here` : null].filter(Boolean).join(' · ');
    group.append(h('button', {
      type: 'button', class: 'card', role: 'radio', 'aria-checked': on ? 'true' : 'false',
      tabindex: on || (!chosen && i === 0) ? '0' : '-1', 'data-k': `card-${b.board}`,
      onclick: () => onPick(b.board),
      onkeydown: (e) => radioKeys(e, group, (v) => onPick(v), list.map((x) => ({ value: x.board }))),
    }, h('span', { class: 'pic' }, screen(boardOf(`${b.board} ${b.name}`), '')), h('span', { class: 'nm' }, b.name), h('small', {}, spec)));
  });
  return group;
}

export function NewBoardPage({ el, heading, steps }) {
  let p = {};
  const stepsAt = (at, show) => steps.update({ at, show });

  function build() {
    const nb = p.nb;
    const port = (p.ports.ports || []).find((x) => x.id === nb.port);
    heading.textContent = 'Set up a new board';
    if (!port) {
      stepsAt(1, true);
      return [errorBox('This port isn\'t there any more. Is the board still plugged in?', () => p.reloadPorts()), link('Back to Boards', '#boards')];
    }
    if (!port.registered) {
      stepsAt(1, true);
      return [
        blk(row(`USB port ${port.id}`, `${cap(portWords(port))}${port.vid ? ` · ${port.vid}:${port.pid}` : ''} · not opened yet`, [], { name: true, pic: ico('usb', 'acc') })),
        h('div', { class: 'blk pad' },
          h('p', { class: 'ttl' }, 'Is this one of your boards?'),
          note('Yes lets agents deck open this port and look at the board. It never opens a port you haven\'t said yes to.'),
          h('div', { class: 'actions' },
            btn('Yes, it\'s mine', (e) => p.register(port, e.currentTarget), 'p', { 'data-k': 'nb-yes' }),
            btn('Not mine', async (e) => { await p.portAction(port, 'forget', {}, e.currentTarget, 'It won\'t be asked about again'); p.go('#boards'); }))),
      ];
    }
    if (!nb.identity && !nb.error && !nb.looking) { p.identify(); }
    stepsAt(2, true);
    if (nb.looking) {
      return [blk(row(`USB port ${port.id}`, 'Looking at the board. This takes a few seconds; its screen may flicker.', [], { name: true, pic: ico('usb', 'acc') })), h('p', { class: 'note', role: 'status' }, 'Asking the board…')];
    }
    if (nb.error) {
      const out = [errorBox(nb.error.message)];
      if (nb.error.data?.bootHelp) out.push(BootHelp({ actions: [btn('Try again', () => p.identify(), 'p')] }).el);
      else out.push(h('div', { class: 'actions' }, btn('Try again', () => p.identify(), 'p'), link('Cancel', '#boards')));
      return out;
    }
    const id = nb.identity;
    const out = [];
    if (id.source === 'session') {
      const d = id.device || {};
      out.push(blk(row(`${d.model || d.type || 'A board'} · firmware ${d.firmware || 'unknown'}`, `It already runs agents deck, as ${d.name || 'a board'}.${id.latest ? ` The latest firmware is ${id.latest}.` : ''}`, [], { name: true, pic: thumb(screen(boardOf(`${d.board || ''} ${d.type || ''}`), 'xs')) })));
    } else {
      const fs = id.flashSize ? ` · ${Math.round(id.flashSize / 1048576)} MB flash` : '';
      const n = firmwareOffers(id).length;
      const none = id.releaseKey ? 'No board in the latest release or built on this computer uses this chip.' : 'No firmware built on this computer is for this chip.';
      out.push(blk(row(`${id.chip}${fs}`, `No agents deck firmware on it yet. ${n === 0 ? none : n === 1 ? 'One board matches this chip.' : `${n} boards match this chip.`}`, [], { name: true, pic: ico('board') })));
    }
    if (id.note) out.push(note(id.note));
    // A file from this computer: through the board's own calls when it runs
    // agents deck, else through the port's (a full image for a blank chip).
    const dev = id.source === 'session' ? id.device : null;
    const ft = dev ? { ...deviceFileTarget(dev), onJob: (job) => { if (p.nbNow() === nb) nb.job = job.id; } }
      : id.source === 'probe' ? { ...portFileTarget(port, id), onJob: (job) => { const now = p.nbNow(); if (now && now.port === port.id) now.job = job.id; } } : null;
    const canFile = dev ? (dev.fileVia || []).length > 0 : !!ft;
    const fileNote = dev ? (dev.fileNote || 'approve the board first') : '';
    const offers = firmwareOffers(id);
    if (offers.length) out.push(sec('Which board is it?', offers.length === 1 ? 'one fits' : `${offers.length} fit this chip`, null, boardCards(offers, nb.choice, (v) => { nb.choice = v; p.redraw(); })));
    if (!id.releaseKey && !offers.length) {
      out.push(note('This copy of agents deck was built from source, so it can\'t check firmware downloaded from a release and won\'t install it. ' +
        'Firmware you build on this computer installs in one click: run agentctl firmware add <folder> with the folder the release script wrote, then look at the board again. ' +
        'Or install a single .bin you built or downloaded with Choose file below.'));
      if (!dev && id.candidates.length) {
        out.push(note(`Pick the full image, the one written at 0x0: from a release, ${id.candidates.map((b) => `agents-deck-${b.board}-<version>.bin`).join(' or ')}.`));
      }
      out.push(note('By hand in a terminal, agentctl flash <port> <image.bin> does the same.'));
    }
    if (ft && !canFile && fileNote) out.push(h('p', { class: 'note', id: `fwn-${ft.key}` }, `To install a firmware file: ${fileNote}.`));
    const chosen = offers.find((b) => b.board === nb.choice);
    const label = !chosen ? 'Pick the board first'
      : chosen.source === 'local' ? `Install ${chosen.version}, built on this computer` : `Install firmware ${chosen.version || id.latest}`;
    if (chosen && chosen.source === 'local') {
      out.push(note(`${chosen.name} ${chosen.version} was built on this computer (agentctl firmware add). ` +
        'It isn\'t a release, so no signature is checked; its files are checked against the manifest that came with them. The full image is written at 0x0 over the cable.'));
    }
    const acts = [];
    if (offers.length) acts.push(btn(label, (e) => p.install(e.currentTarget, chosen), 'p', { disabled: !chosen, 'data-k': 'nb-install' }));
    if (ft) acts.push(...FileButton({ target: ft, canFile, why: fileNote, kind: offers.length ? '' : 'p', busy: p.files[ft.key], onFile: (f) => p.onFile(ft, f) }).nodes);
    acts.push(link('Cancel', '#boards'));
    out.push(h('div', { class: 'actions' }, ...acts,
      offers.length ? h('span', { class: 'sub' }, 'Picked the wrong one? Nothing breaks: install again with the right board.') : null));
    const file = ft && p.files[ft.key];
    if (file) out.push(FirmwareFile({ target: ft, state: file, onClose: () => p.closeFile(ft.key), onInstall: (button) => p.installFile(ft, file, button) }).el);
    return out;
  }

  function update(props) {
    p = props;
    swap(el, build, props.force);
  }
  return { el, update };
}
