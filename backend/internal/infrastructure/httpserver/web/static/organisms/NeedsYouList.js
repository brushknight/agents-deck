// NeedsYouList: who needs you, as a section of rows: Home's "Needs you"
// (Telegram's cards first, then the agents that ask), and "Next waiting" on
// an agent's page.
//
// props: id (the section's id), title, agents (those that ask), cards
// (other rows before them: elements), empty (what it says with none; leave
// it out to show the list only), href(a) (where a row goes), fx(a) (its
// pet's hatching and born), max (rows at most), machine(a) (the machine it
// runs on, { name, color }, in a workspace of more than one; else null).
// update(props) draws it again.

import { h, put } from '../atoms/dom.js';
import { NeedsYouRow } from '../molecules/NeedsYouRow.js';

export function NeedsYouList(props) {
  const el = h('section', { class: 'sec', id: props.id });
  function update({ title, agents, cards = [], empty, href, fx, max = agents.length, machine = () => null }) {
    const rows = agents.slice(0, max).map((a) => NeedsYouRow({ agent: a, href: href(a), fx: fx(a), machine: machine(a) }).el);
    put(el, h('div', { class: 'rule' }, h('h2', {}, title)),
      agents.length || cards.length || empty === undefined ? h('div', { class: 'qlist' }, cards, rows) : h('p', { class: 'sub' }, empty));
  }
  update(props);
  return { el, update };
}
