// Section: a part of a page under its rule: the name, a line on the right
// (meta), a link (more: [text, href]) and tools after it, then the content.
//
// props: title, meta, more, tools (elements at the end of the rule),
// content (elements). update(props) redraws it with new ones.

import { h, put } from '../atoms/dom.js';

export function Section(props) {
  const el = h('section', { class: 'sec', 'data-sec': props.title.toLowerCase() });
  function update({ title, meta, more, tools = [], content = [] }) {
    el.setAttribute('data-sec', title.toLowerCase());
    put(el,
      h('div', { class: 'rule' }, h('h2', {}, title), meta ? h('span', { class: 'm' }, meta) : null,
        more ? h('a', { href: more[1] }, `${more[0]} →`) : null, ...tools),
      ...content);
  }
  update(props);
  return { el, update };
}
