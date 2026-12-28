// The reads: one function per thing the dashboard reads from the service.
// Pages call them and pass what they get down; components never do.

import { api, ApiError } from './client.js';

const enc = encodeURIComponent;

// What the page keeps, by name, and where each is read (load in the page).
const PATHS = {
  system: '/admin/v1/system', settings: '/admin/v1/settings', devices: '/admin/v1/devices',
  ports: '/admin/v1/ports', update: '/admin/v1/update', agents: '/admin/v1/agents', diag: '/admin/v1/diagnostics',
  live: '/v1/live', state: '/v1/state', telegram: '/admin/v1/telegram', projects: '/admin/v1/projects', accounts: '/v1/accounts', mcp: '/admin/v1/mcp', bt: '/admin/v1/bluetooth', btBoards: '/admin/v1/bluetooth/boards', jobList: '/admin/v1/jobs', cpu: '/admin/v1/cpu',
  machines: '/admin/v1/machines', views: '/admin/v1/machines/views',
};

// Viewing another machine of the workspace: while a view is open (setView
// names the machine), the reads below come from that machine, through this
// machine's service (GET /admin/v1/machines/{name}/view/{what}): what the
// other machine lets a view read, and nothing else. The workspace's own
// lists (machines, views) are always this machine's. What a view can't
// read answers empty where a page needs something to draw (no live
// sessions, no queue), and says so otherwise.
const VIEW_READS = new Set(['state', 'accounts', 'system', 'settings', 'update', 'agents', 'projects', 'devices', 'ports', 'mcp']);
const ALWAYS_HERE = new Set(['machines', 'views']);
const VIEW_EMPTY = { live: { sessions: [] }, cpu: null, jobList: { jobs: [] } };
let viewing = '';
// The view epoch counts every change of whose deck is on screen. A read
// asked before a change and answered after it belongs to the other machine:
// its answer, or its error, is dropped (STALE_VIEW), so one machine's agents
// never land as another's.
let epoch = 0;
export function setView(name) { viewing = name || ''; epoch++; }
export const viewOf = () => viewing;
export const viewEpoch = () => epoch;
export const STALE_VIEW = 'stale-view';
const stale = () => new ApiError(STALE_VIEW, 'The deck on screen changed while this was read.');
// kept: the read's answer, unless the deck on screen changed meanwhile.
function kept(reading) {
  const at = epoch;
  return Promise.resolve(reading).then(
    (r) => { if (at !== epoch) throw stale(); return r; },
    (e) => { throw at !== epoch ? stale() : e; },
  );
}
// NOT_IN_VIEW: the status of a read a view doesn't have.
export const NOT_IN_VIEW = 'not-in-view';
const notInView = () => Promise.reject(new ApiError(NOT_IN_VIEW, `A view doesn't show this part of ${viewing}. Leave the view to see this machine's own.`));
const viewRead = (what) => api('GET', `/admin/v1/machines/${enc(viewing)}/view/${what}`);

// read: one of the page's things by its name (system, state, devices...).
// The workspace's own lists are this machine's whichever deck is on screen,
// so a change of view doesn't drop them.
export const read = (what) => {
  if (ALWAYS_HERE.has(what)) return api('GET', PATHS[what]);
  if (!viewing) return kept(api('GET', PATHS[what]));
  if (VIEW_READS.has(what)) return kept(viewRead(what));
  if (what in VIEW_EMPTY) return Promise.resolve(VIEW_EMPTY[what]);
  return notInView();
};

// Who uses the CPU the most.
export const cpuTop = () => kept(viewing ? Promise.resolve(null) : api('GET', '/admin/v1/cpu?top=6'));
// An agent's queued prompts.
export const agentQueue = (id) => kept(viewing ? Promise.resolve({ queue: [] }) : api('GET', `/v1/agents/${enc(id)}/queue`));
// An agent's latest restart: restarting, restarted, skipped or failed.
export const agentRestart = (id) => kept(viewing ? notInView() : api('GET', `/admin/v1/agents/${enc(id)}/restart`));
// A project's day: what its agents did today.
export const projectToday = (name) => kept(viewing ? notInView() : api('GET', `/admin/v1/projects/${enc(name)}/today`));
// One job (a flash, an update, adding a board) and how far it got.
export const job = (id) => kept(viewing ? notInView() : api('GET', `/admin/v1/jobs/${enc(id)}`));
// The agent map: links and positions.
export const deckMap = () => kept(viewing ? viewRead('map') : api('GET', '/v1/map'));
