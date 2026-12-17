// Projects: the folders agents start in. Pure, no DOM.

import { tilde } from './formats.js';

export const sameFolder = (cwd, folder) => !!cwd && (cwd === folder || tilde(cwd) === folder || tilde(cwd) === tilde(folder));
// A project's folders, in full where the service says (older ones have one).
export const projFolders = (p) => (p.paths?.length ? p.paths : p.folders?.length ? p.folders : [p.path || p.folder]).filter(Boolean);
// The service says which project each agent works in (agent.project): the one whose folder holds its
// folder, the deepest winning. Until the deck's state catches up with a project just saved, an agent
// right in one of its folders counts.
export const inProject = (a, p) => (a.project ? a.project.id === p.id : projFolders(p).some((f) => sameFolder(a.cwd, f)));
export const lastPart = (f) => tilde(f).split('/').filter(Boolean).pop() || f;
