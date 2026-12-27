// The reads: one function per thing the dashboard reads from the service.
// Pages call them and pass what they get down; components never do.

import { api } from './client.js';

const enc = encodeURIComponent;

// What the page keeps, by name, and where each is read (load in the page).
const PATHS = {
  system: '/admin/v1/system', settings: '/admin/v1/settings', devices: '/admin/v1/devices',
  ports: '/admin/v1/ports', update: '/admin/v1/update', agents: '/admin/v1/agents', diag: '/admin/v1/diagnostics',
  live: '/v1/live', state: '/v1/state', telegram: '/admin/v1/telegram', projects: '/admin/v1/projects', accounts: '/v1/accounts', mcp: '/admin/v1/mcp', bt: '/admin/v1/bluetooth', btBoards: '/admin/v1/bluetooth/boards', jobList: '/admin/v1/jobs', cpu: '/admin/v1/cpu',
  machines: '/admin/v1/machines',
};

// read: one of the page's things by its name (system, state, devices...).
export const read = (what) => api('GET', PATHS[what]);

// Who uses the CPU the most.
export const cpuTop = () => api('GET', '/admin/v1/cpu?top=6');
// An agent's queued prompts.
export const agentQueue = (id) => api('GET', `/v1/agents/${enc(id)}/queue`);
// An agent's latest restart: restarting, restarted, skipped or failed.
export const agentRestart = (id) => api('GET', `/admin/v1/agents/${enc(id)}/restart`);
// A project's day: what its agents did today.
export const projectToday = (name) => api('GET', `/admin/v1/projects/${enc(name)}/today`);
// One job (a flash, an update, adding a board) and how far it got.
export const job = (id) => api('GET', `/admin/v1/jobs/${enc(id)}`);
// The agent map: links and positions.
export const deckMap = () => api('GET', '/v1/map');
