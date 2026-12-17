// ReadyRow: something ready for you, as a row (Home's side column): a
// picture, an eyebrow and a name; it opens where the thing is.
//
// props: vis (the picture: an element), eyebrow, title, href, onclick.
// update(props) draws the row again.

import { h, put } from '../atoms/dom.js';

export function ReadyRow(props) {
  const el = h('a', { class: 'rrow' });
  let click = null;
  function update({ vis, eyebrow, title, href, onclick }) {
    el.setAttribute('href', href);
    if (click) el.removeEventListener('click', click);
    click = onclick || null;
    if (click) el.addEventListener('click', click);
    put(el, h('span', { class: 'vis' }, vis), h('span', { class: 'grow' }, h('span', { class: 'eyebrow acc2' }, eyebrow), h('span', { class: 'nm' }, title)));
  }
  update(props);
  return { el, update };
}
