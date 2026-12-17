// Home by project: the agents under their project (a header per project, No
// project last). Pure functions on /v1/state and the projects list, no DOM.

import { bySlot } from './deckPages.js';

export const NO_PROJECT = 'none';
export const groupKey = (a) => a.project?.id || NO_PROJECT;
export const lastSegment = (p) => p.replace(/[/\\]+$/, '').split(/[/\\]/).pop() || p;
// hasProjects: the By project switch shows once there are projects, or agents in one.
export const hasProjects = (projects, agents) => (projects || []).length > 0 || agents.some((a) => a.project);

// projectGroups: the agents by project, in the Projects list's order (any it
// doesn't list yet by name), No project last; each in the deck's order.
export function projectGroups(projects, agents) {
  const list = projects || [];
  const order = new Map(list.map((p, i) => [p.id, i]));
  const groups = new Map();
  for (const a of bySlot(agents)) {
    const k = groupKey(a);
    if (!groups.has(k)) groups.set(k, { key: k, name: a.project?.name || 'No project', agents: [], project: list.find((p) => p.id === k) });
    groups.get(k).agents.push(a);
  }
  const rank = (g) => (g.key === NO_PROJECT ? 2e6 : order.get(g.key) ?? 1e6);
  return [...groups.values()].sort((x, y) => rank(x) - rank(y) || x.name.localeCompare(y.name));
}

// groupFolders: which of the project's folders its agents are in, with
// counts, in the project's own order: [{path, n}]. Only when it has more
// than one folder, or its agents are in more than one.
export function groupFolders(g) {
  const n = new Map();
  for (const a of g.agents) if (a.projectFolder) n.set(a.projectFolder, (n.get(a.projectFolder) || 0) + 1);
  const known = g.project?.paths || g.project?.folders || [];
  if (known.length < 2 && n.size < 2) return [];
  const at = (p) => { const i = known.indexOf(p); return i < 0 ? known.length : i; };
  return [...n].map(([path, c]) => ({ path, n: c })).sort((x, y) => at(x.path) - at(y.path) || y.n - x.n || x.path.localeCompare(y.path));
}

// homeFilter: the project shown; a group that is gone shows them all.
export const homeFilter = (groups, filter) => (groups.some((g) => g.key === filter) ? filter : 'all');
