// Card: the card for something ready for you or waiting on you: a picture
// on the left (vis), an eyebrow, a title, a line, and its actions. cls adds
// flat (no picture column) and the like.
//
// props: vis, eyebrow, title, meta, actions (elements), cls. update(props)
// redraws it with new ones.

import { h, put } from '../atoms/dom.js';

const classOf = (cls) => `rcard ${cls || ''}`.trim();

export function Card(props) {
  const el = h('div', { class: classOf(props.cls) });
  function update({ vis, eyebrow, title, meta, actions, cls }) {
    el.className = classOf(cls);
    put(el,
      vis ? h('div', { class: 'vis' }, vis) : null,
      h('div', { class: 'bd' },
        h('span', { class: 'eyebrow acc2' }, eyebrow),
        title ? h('span', { class: 'ttl' }, title) : null,
        meta ? h('span', { class: 'meta' }, meta) : null,
        actions && actions.length ? h('div', { class: 'act' }, actions) : null));
  }
  update(props);
  return { el, update };
}
