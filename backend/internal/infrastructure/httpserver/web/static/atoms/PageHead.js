// PageHead: a page's eyebrow and headline; the headline may end in an
// orange italic word (em).
//
// props: eyebrow, title, em. update(props) takes new ones.

import { h, put } from './dom.js';

export function PageHead(props) {
  const el = h('header', { class: 'hd' });
  function update(next) {
    const { eyebrow, title, em } = next;
    put(el, h('span', { class: 'eyebrow acc' }, eyebrow), h('h1', {}, title, em ? ' ' : null, em ? h('em', {}, em) : null));
  }
  update(props);
  return { el, update };
}
