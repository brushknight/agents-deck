// PanelHead: the line over Panel view's grid, as the wall panel draws it:
// the deck's critter, how many agents, "needs you" on that screen, and how
// many wait for you and how many run.
//
// props: face (the critter: an element), agents, needsYou (the "Needs you"
// screen is shown), machines (in a workspace of more than one machine,
// every machine: { name, color, reachable }, as letters at the end, grey
// while one is out of reach), away (the service's word for that).
// update(props) draws it again.

import { h, put } from '../atoms/dom.js';
import { asksYou } from '../rules/agent.js';
import { MachineLetter } from '../atoms/MachineLetter.js';

export function PanelHead(props) {
  const el = h('div', { class: 'pvhead mono' });
  const face = h('span', { class: 'pvface' }, props.face);
  function update({ agents: all, needsYou, machines = [], away = '' }) {
    const wait = all.filter(asksYou).length, run = all.filter((a) => a.status === 'running').length;
    put(el, face, h('span', {}, `×${all.length}`),
      needsYou ? h('span', { class: 'acc' }, ' · needs you') : null, h('span', { class: 'sp' }),
      wait ? h('span', { class: 'acc' }, `${wait} wait`) : null, wait && run ? ' · ' : null, run ? h('span', { class: 'acc' }, `${run} run`) : null,
      machines.length ? h('span', { class: 'mnpv', role: 'img', 'aria-label': `Machines: ${machines.map((m) => (m.reachable ? m.name : `${m.name}, ${away}`)).join('; ')}` },
        machines.map((m) => MachineLetter({ name: m.name, color: m.color, off: !m.reachable, size: 'sm', title: m.reachable ? m.name : `${m.name}, ${away}` }).el)) : null);
  }
  update(props);
  return { el, update };
}
