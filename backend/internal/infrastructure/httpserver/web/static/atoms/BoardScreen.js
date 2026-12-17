// BoardScreen: a board's own screen in its frame (static/boards/<board>.png),
// or its outline when the page has no picture of it. size: xs, '' (64),
// mid, lg or xl; off: the board is offline.
//
// props: board (rules/boards.js), size, off, kind. update(props) redraws it.

import { h, put } from './dom.js';
import { icon } from './icon.js';

export function BoardScreen(props) {
  const el = h('span', { class: 'scr', 'aria-hidden': 'true' });
  function update({ board = '', size = '', off = false, kind = '' }) {
    const round = /lcd-21|lcd-28c/.test(board), strip = /lcd-147/.test(board);
    const cls = ['scr', size, round ? 'round' : '', strip ? 'strip' : '', off ? 'off' : ''].filter(Boolean).join(' ');
    el.className = board ? cls : `${cls} none`;
    put(el, board ? h('img', { src: `./boards/${board}.png`, alt: '', decoding: 'async' }) : icon(kind === 'network' ? 'phone' : 'board', size === 'xs' ? 16 : 26, 1.8));
  }
  update(props);
  return { el, update };
}

// thumb: a small screen in a fixed width, so names line up in a list.
export const thumb = (el) => h('span', { class: 'thumb' }, el);
