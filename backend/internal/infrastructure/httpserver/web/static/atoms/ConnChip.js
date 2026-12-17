// ConnChip: how a paired device is connected, in a chip of one fixed size:
// Cut off, Waiting, Updating 40%, Offline, or the way it is connected.
//
// props: device, job (the job its line names, when the page knows it).
// update(props) changes the words and the colour.

import { Chip } from './Chip.js';
import { VIA, VIA_ICON } from '../rules/links.js';

function look(d, j) {
  if (d.state === 'revoked') return { text: 'Cut off', cls: 'off st' };
  if (d.state === 'waiting') return { text: 'Waiting', cls: 'fill st' };
  if (d.job) return { text: j ? `Updating ${j.percent}%` : 'Updating', cls: 'acc st' };
  if (!d.online) return { text: 'Offline', cls: 'off st', icon: 'offline' };
  return { text: VIA[d.connection] || 'Connected', cls: 'ok st', icon: VIA_ICON[d.connection] };
}

export function ConnChip({ device, job }) {
  const chip = Chip(look(device, job));
  return { el: chip.el, update: (p) => chip.update(look(p.device, p.job)) };
}
