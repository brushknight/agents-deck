// MiniDeck: the deck in small, beside an agent (its page) or where a new one
// lands (Start an agent): one page of 16 faces and free spots, the agent or
// the spot outlined.
//
// props: agents, page, current (the agent's id), landing (the spot's slot),
// fx(a) (its pet's hatching and born). update(props) draws it again.

import { h, put } from '../atoms/dom.js';
import { AgentFace } from '../atoms/AgentFace.js';
import { agentName } from '../rules/agent.js';
import { SPOTS } from '../rules/deckPages.js';
import { ORANGE, TERM, PANEL, DIM } from '../art/colors.js';

export function MiniDeck(props) {
  const el = h('div', { class: 'mini' });
  function update({ agents, page, current: cur, landing, fx }) {
    el.setAttribute('aria-label', `The deck, page ${page + 1}`);
    const at = new Map(agents.map((a) => [a.slot, a]));
    const cells = [];
    for (let i = 0; i < SPOTS; i++) {
      const slot = page * SPOTS + i;
      const a = at.get(slot);
      const isCur = (a && a.id === cur) || slot === landing;
      if (a) {
        const c = h('a', { href: `#agent/${encodeURIComponent(a.id)}`, class: `${a.status === 'waiting' ? 'w' : ''}${isCur ? ' cur' : ''}`.trim() || null, 'aria-label': agentName(a), title: agentName(a) });
        c.style.setProperty('--body', a.status === 'waiting' ? TERM : ['idle', 'exited', 'starting'].includes(a.status) ? DIM : ORANGE);
        c.style.setProperty('--cut', a.status === 'waiting' ? ORANGE : PANEL);
        c.append(AgentFace({ cls: 'spr c dk', agent: a, pose: a.status === 'waiting' ? 'wait' : 'idle', fx: fx(a) }).el);
        cells.push(c);
      } else cells.push(h('a', { href: `#start/${slot}`, class: `f${isCur ? ' cur' : ''}`, 'aria-label': `Free spot ${i + 1}` }));
    }
    put(el, cells);
  }
  update(props);
  return { el, update };
}
