// ProjectGroups: Home by project, or by machine: a section per project or
// machine (or only the chosen one), with its name, how many agents, the
// folders they are in, and their tiles. Each section is kept per group, so
// the tiles in it move only when they have to.
//
// update({ groups, filter, tile, away }): groups from rules/projectGroups.js
// or rules/machines.js (a machine's group has machine: { name, color,
// reachable }, and its header the machine's letter), the shown filter
// ('all' or a group's key), the agent's tile element, and the service's
// word for a machine out of reach; update({ off: true }) empties it (Home
// shows its pages).

import { h, put } from '../atoms/dom.js';
import { plural } from '../rules/words.js';
import { groupFolders, lastSegment } from '../rules/projectGroups.js';
import { reconcile } from './DeckGrid.js';
import { MachineLetter } from '../atoms/MachineLetter.js';

export function ProjectGroups() {
  const el = h('div', { class: 'pgroups' });
  const groupEls = new Map();
  function update({ groups, filter: cur, tile, off, away = '' }) {
    if (off) { reconcile(el, []); return; }
    const els = groups.filter((g) => cur === 'all' || g.key === cur).map((g) => {
      let s = groupEls.get(g.key);
      if (!s) {
        s = { head: h('div', { class: 'rule' }), folders: h('p', { class: 'sub pgf' }), grid: h('div', { class: 'grid4' }) };
        s.sec = h('section', { class: 'pgroup', 'data-group': g.key }, s.head, s.folders, s.grid);
        groupEls.set(g.key, s);
      }
      const m = g.machine;
      const gone = m && !m.reachable && away;
      s.head.replaceChildren(h('h2', {}, m ? [MachineLetter({ name: m.name, color: m.color, off: !m.reachable, size: 'sm' }).el, ' '] : null, g.name),
        h('span', { class: 'm' }, `${plural(g.agents.length, 'agent')}${gone ? ` · ${away}` : ''}`));
      const fs = groupFolders(g);
      s.folders.hidden = !fs.length;
      put(s.folders, ...fs.flatMap((f, i) => [i ? ' · ' : null, h('span', { title: f.path }, `${lastSegment(f.path)} ${f.n}`)]));
      s.grid.setAttribute('aria-label', `Agents in ${g.name}`);
      reconcile(s.grid, g.agents.map(tile));
      return s.sec;
    });
    reconcile(el, els);
  }
  return { el, update };
}
