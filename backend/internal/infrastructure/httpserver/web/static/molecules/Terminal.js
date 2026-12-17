// Terminal: what a terminal would show: a bar with a title, the lines, and
// a row of controls under them (foot). cls adds hot (orange: an update).
//
// props: cls, bar (the bar's text; no bar without it), lines (elements;
// prompt(cmd) makes a "$ cmd" line), foot (elements). update(props) redraws
// it with new ones.

import { h, put } from '../atoms/dom.js';

const classOf = (cls) => `term ${cls || ''}`.trim();

export function Terminal(props) {
  const el = h('div', { class: classOf(props.cls) });
  function update({ cls, bar, lines = [], foot }) {
    el.className = classOf(cls);
    put(el,
      bar ? h('div', { class: 'bar' }, h('i', {}), bar) : null,
      h('div', { class: 'body' }, ...lines),
      foot ? h('div', { class: 'ln' }, ...foot) : null);
  }
  update(props);
  return { el, update };
}

// prompt: a line with a command typed at the prompt.
export const prompt = (cmd) => h('div', {}, h('span', { class: 'p' }, '$ '), h('span', { class: 'w' }, cmd));
