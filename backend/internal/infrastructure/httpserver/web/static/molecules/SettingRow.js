// SettingRow: a line in a block: a picture, a title with a line under it,
// and controls on the right. name marks the title as a name (a board's, a
// token's): mono, one line, cut with … and whole in its tooltip.
//
// props: title, meta, right (an element or a list), and
//   name, off (dimmed), cls, id (data-row), pic (the picture), below (under
//   the title), extra (full-width rows under it)
// update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';

const classOf = (cls) => `row${cls ? ` ${cls}` : ''}`;

export function SettingRow(props) {
  const el = h('div', { class: classOf(props.cls), 'data-row': props.id });
  function update(p) {
    const { title, meta, right } = p;
    const t = p.name
      ? h('span', { class: `nm${p.off ? ' off' : ''}`, title: typeof title === 'string' ? title : null }, title)
      : h('span', { class: `ttl${p.off ? ' txt dim' : ''}` }, title);
    const m = meta ? h('span', { class: p.name ? 'sub' : 'txt dim' }, meta) : null;
    el.className = classOf(p.cls);
    if (p.id === undefined || p.id === null || p.id === false) el.removeAttribute('data-row'); else el.setAttribute('data-row', String(p.id));
    put(el,
      p.pic,
      h('div', { class: 'grow' }, t, m, p.below),
      right && [right].flat().filter(Boolean).length ? h('div', { class: 'r' }, right) : null,
      p.extra ? [p.extra].flat().filter(Boolean).map((e) => (e.classList ? (e.classList.add('full'), e) : e)) : null);
  }
  update(props);
  return { el, update };
}
