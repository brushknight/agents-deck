// MagicTrick: the Boards page's Magic trick: a knock on the receiver (a
// board with a motion sensor) takes the agents the giver shows, the next
// knock gives them back. Off by default; while off, nothing happens. The
// switch, the giver and the receiver with their corners, and how to use it.
//
// props: magic (settings.magic; absent on an older service), devices (GET
// /admin/v1/devices), onSave(magic, button): saves the trick's settings.
// update(props) is not needed: the page redraws it.

import { h } from '../atoms/dom.js';
import { ico } from '../atoms/icon.js';
import { Switch } from '../atoms/Switch.js';
import { Note } from '../atoms/Note.js';
import { Select } from '../atoms/Select.js';
import { BoardScreen } from '../atoms/BoardScreen.js';
import { Section } from '../molecules/Section.js';
import { Block } from '../molecules/Block.js';
import { devBoard } from '../rules/boards.js';
import { CORNERS } from '../rules/magic.js';

const pickSel = (label, options, current, onChange, key, opts = {}) => Select({ label, options, current, onChange, key, disabled: opts.disabled, empty: opts.empty }).el;
const devScreen = (d, size) => BoardScreen({ board: devBoard(d), size, off: !d.online, kind: d.kind }).el;
const blk = (...rows) => Block({ rows }).el;

export function MagicTrick({ magic: m, devices, onSave }) {
  if (!m) return { el: Section({ title: 'Magic trick', content: [Note({ text: 'This service has no magic trick: update agents deck.' }).el] }).el, update: () => {} };
  const devs = (devices?.devices || []).filter((d) => d.state === 'active');
  const receivers = devs.filter((d) => d.motion);
  const save = (patch, el) => onSave({ ...m, ...patch }, el);
  const ready = m.giver && m.receiver;
  const devOpts = (list) => list.map((d) => ({ value: d.id, text: d.name }));
  const giver = devs.find((d) => d.id === m.giver), receiver = devs.find((d) => d.id === m.receiver);
  const side = (eyebrow, words, dev, picker, corners) => h('div', { class: 'blk pad' },
    h('div', { class: 'grow' }, h('span', { class: 'eyebrow acc2' }, eyebrow), h('span', { class: 'sub' }, words)),
    h('div', { class: 'mrole' }, h('span', { class: 'm6' }, dev ? devScreen(dev, 'mid') : BoardScreen({ board: '', size: 'mid' }).el),
      h('div', { class: 'pickcol' }, picker, ...corners)));
  const cornerPick = (label, key) => [h('span', { class: 'kl' }, label), pickSel(label, CORNERS, m[key], (v) => save({ [key]: v }), `magic-${key}`)];
  const el = Section({
    title: 'Magic trick', meta: 'knock to move agents',
    content: [
      blk(h('div', { class: 'row' }, ico('magic', 'acc'),
        h('div', { class: 'grow' }, h('span', { class: 'ttl' }, 'Knock on the receiver to take the giver\'s agents'), h('span', { class: 'txt dim' }, ready ? 'Knock again to give them back. Off: nothing happens.' : 'Pick a giver and a receiver first.')),
        Switch({ label: 'Magic trick', on: m.on, onChange: (on, el2) => save({ on }, el2), disabled: !ready && !m.on }).el)),
      h('div', { class: 'pair' },
        side('Giver', 'Any screen. Its agents fly off, and their places stay empty until they come back.', giver,
          pickSel('Choose the giver', devOpts(devs.filter((d) => d.id !== m.receiver)), m.giver, (v) => save({ giver: v }), 'magic-giver', { empty: 'Choose a device' }),
          [...cornerPick('On the giver, they leave to', 'giverLeave'), ...cornerPick('On the giver, they come back from', 'giverArrive')]),
        side('Receiver', receivers.length ? 'A board with a motion sensor: you knock on it, the agents fly onto it.' : 'Needs a board with a motion sensor (the 1.8 inch AMOLED). Plug one in and it shows up here.', receiver,
          pickSel('Choose the receiver', devOpts(receivers.filter((d) => d.id !== m.giver)), m.receiver, (v) => save({ receiver: v }), 'magic-receiver', { empty: 'Choose a device', disabled: !receivers.length }),
          [...cornerPick('On the receiver, they arrive from', 'receiverArrive'), ...cornerPick('On the receiver, they leave to', 'receiverLeave')])),
      blk(...[
        'On the receiver, pull the menu down from the top edge and switch Magic trick on.',
        'Knock once on the receiver to take the agents.',
        'Knock again on its grid to give them back. Then switch it off in the same menu.',
      ].map((t, i) => h('div', { class: 'row thin' }, h('span', { class: 'num' }, String(i + 1)), h('span', { class: 'txt' }, t)))),
    ],
  }).el;
  return { el, update: () => {} };
}
