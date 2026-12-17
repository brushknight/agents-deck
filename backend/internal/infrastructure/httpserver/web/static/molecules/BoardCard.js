// BoardCard: a board of yours in the Boards grid: its screen (UPDATE on it
// when an update is ready), its name, and how it is connected. It links to
// the board's page.
//
// props: device, job (the job its line names, when the page knows it).
// update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';
import { BoardScreen } from '../atoms/BoardScreen.js';
import { ConnChip } from '../atoms/ConnChip.js';
import { devBoard, hasUpdate } from '../rules/boards.js';

export function BoardCard(props) {
  const el = h('a', { class: 'board' });
  function update({ device: d, job }) {
    const off = !d.online || d.state === 'revoked';
    const upd = hasUpdate(d) && !d.job;
    el.setAttribute('href', `#board/${encodeURIComponent(d.id)}`);
    el.setAttribute('aria-label', `${d.name}${upd ? ', update ready' : ''}`);
    put(el,
      h('span', { class: 'stage' }, h('span', {}, BoardScreen({ board: devBoard(d), size: 'lg', off: !d.online, kind: d.kind }).el, upd ? h('span', { class: 'upd', 'aria-hidden': 'true' }, 'UPDATE') : null)),
      h('b', { class: off ? 'off' : '', title: d.name }, d.name),
      ConnChip({ device: d, job }).el);
  }
  update(props);
  return { el, update };
}
