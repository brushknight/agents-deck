// NearbyBoard: a board the computer hears over Bluetooth: its screen, name,
// model, firmware, how well it is heard, and whether it is yours; one in
// setup (or paired but not added here) gets what it may do and Add.
//
// props: board (from GET /admin/v1/bluetooth/boards), nameOf(device id)
// (a board of yours by its name), scope (picked before Add), onScope(value),
// onAdd(button). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';
import { Button } from '../atoms/Button.js';
import { BoardScreen, thumb } from '../atoms/BoardScreen.js';
import { ChoiceGroup } from './ChoiceGroup.js';
import { boardOf } from '../rules/boards.js';
import { SCOPES } from '../rules/scopes.js';

// signal: how well the computer hears a board, in words; the number in the tooltip.
function signal(rssi) {
  if (!rssi) return null;
  const w = rssi >= -60 ? 'strong' : rssi >= -75 ? 'ok' : 'weak';
  return h('span', { class: w === 'weak' ? 'err' : '', title: `${rssi} dBm` }, `signal ${w}`);
}

export function NearbyBoard(props) {
  const el = h('div', { class: 'found' });
  function update({ board: b, nameOf, scope, onScope, onAdd }) {
    const right = [];
    let state;
    if (b.added) state = `Yours: ${nameOf(b.device)}`;
    else if (b.setup || b.boardId) {
      // Paired but not added here: a bond this computer may still hold (an
      // add that didn't finish). Adding it again needs no code then.
      if (b.setup) state = b.device ? `In setup · was ${nameOf(b.device)}` : 'In setup';
      else state = b.device ? `Paired, not added here · ${nameOf(b.device)}` : 'Paired with this computer or another';
      right.push(ChoiceGroup({ label: `What ${b.name} may do`, options: SCOPES.slice(0, 2), current: scope || 'act', onChange: onScope, key: `bts-${b.id}` }).el,
        Button({ text: 'Add', onClick: (e) => onAdd(e.currentTarget), cls: 'p', attrs: { 'data-k': `bta-${b.id}` } }).el);
    } else state = 'Couldn\'t read it: bring it closer';
    const what = [b.model || b.board || 'a board', b.firmware ? `firmware ${b.firmware}` : ''].filter(Boolean).join(' · ');
    const sig = signal(b.rssi);
    const meta = h('span', {}, what, sig ? ' · ' : '', sig, ` · ${state}`);
    el.setAttribute('data-row', `bt-${b.id}`);
    put(el, thumb(BoardScreen({ board: boardOf(b.board), size: 'xs', off: !b.setup && !b.added }).el),
      h('div', { class: 'grow' }, h('span', { class: `nm${!b.setup && !b.added ? ' off' : ''}` }, b.name || b.id), h('span', { class: 'sub' }, meta)), ...right);
  }
  update(props);
  return { el, update };
}
