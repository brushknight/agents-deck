// BootHelp: what to do when a board on USB doesn't answer (its BOOT and RST
// buttons), with the actions that go with it (Try again, Stop...).
//
// props: actions (elements). update(props) redraws it with new ones.

import { SettingRow } from './SettingRow.js';
import { Block } from './Block.js';

const line = (actions) => SettingRow({ title: 'Board not answering?', meta: 'Hold BOOT, press RST, let go of BOOT, then try again. On boards without buttons, unplug it, hold BOOT while plugging it back in.', right: actions || [] }).el;

export function BootHelp({ actions }) {
  const block = Block({ rows: [line(actions)] });
  return { el: block.el, update: (p) => block.update({ rows: [line(p.actions)] }) };
}
