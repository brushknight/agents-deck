// NeedsYouRow: an agent that needs you, as a row (Home's side column, and
// "Next waiting" on an agent's page): its face, its name and the short
// question it asks. The row opens the agent.
//
// props: agent, href (where the row goes), fx ({ hatching, born } for its pet),
// machine ({ name, color } in a workspace of more than one machine: its
// letter at the row's end).
// update(props) draws the row again.

import { h, put } from '../atoms/dom.js';
import { AgentFace } from '../atoms/AgentFace.js';
import { MachineLetter } from '../atoms/MachineLetter.js';
import { agentName, askOf } from '../rules/agent.js';
import { ORANGE, TERM } from '../art/colors.js';

export function NeedsYouRow(props) {
  const el = h('a', { class: 'qrow' });
  function update({ agent: a, href, fx, machine }) {
    el.setAttribute('href', href);
    const face = h('span', { class: 'face dk' });
    face.style.setProperty('--body', ORANGE);
    face.style.setProperty('--cut', TERM);
    face.append(AgentFace({ cls: 'spr c', agent: a, pose: 'wait', fx }).el);
    put(el, face, h('span', { class: 'grow' }, h('span', { class: 'eyebrow', title: agentName(a) }, agentName(a)), h('span', { class: 'mono q' }, askOf(a).q)),
      machine ? MachineLetter({ name: machine.name, color: machine.color, size: 'rr', title: `runs on ${machine.name}` }).el : null);
  }
  update(props);
  return { el, update };
}
