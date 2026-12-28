// The writes: one function per thing the dashboard asks the service to do
// (docs/protocol.md). Organisms get the ones they need as arguments; pages
// call them. Each sends exactly the request the CLI and the API table name.

import { api, upload } from './client.js';

const enc = encodeURIComponent;
const agentPost = (id, path, body) => api('POST', `/v1/agents/${enc(id)}/${path}`, body);

// ---- an agent on the deck (/v1/agents/<id>/...)

export const agentFocus = (id) => agentPost(id, 'focus', {});
export const agentResume = (id) => agentPost(id, 'resume', {});
export const agentInterrupt = (id) => agentPost(id, 'interrupt', {});
export const agentAnswer = (id, promptId, key) => agentPost(id, 'answer', { promptId, key });
// body: { text, mode } or { text, interrupt: true }
export const agentPrompt = (id, body) => agentPost(id, 'prompt', body);
export const agentHandoff = (id, account) => agentPost(id, 'handoff', { account });
export const agentDismiss = (id) => agentPost(id, 'dismiss', {});
// body: { shape, color } or { auto: true }
export const agentHat = (id, body) => agentPost(id, 'hat', body);
export const agentMove = (id, slot) => agentPost(id, 'move', { slot });
// agentRestart: the agent starts again on its own conversation (agentctl
// restart). body: { force } restarts it while it works or asks. The answer
// is its result: restarting, or skipped or failed (an ApiError whose data
// has it).
export const agentRestart = (id, body) => api('POST', `/admin/v1/agents/${enc(id)}/restart`, body);
export const petHatch = (id) => agentPost(id, 'pet/hatch');
export const queueCancel = (id, itemId) => api('POST', `/v1/agents/${enc(id)}/queue/${enc(itemId)}/cancel`);

// ---- the deck

export const restoreAll = () => api('POST', '/v1/restore', {});
// liveAdd puts a running session on the deck, in a slot when one is given.
export const liveAdd = (sessionId, slot) => api('POST', `/v1/live/${enc(sessionId)}/add`, slot != null ? { slot } : {});
export const folderHat = (folder, hat) => api('POST', '/v1/hats', { folder, shape: hat.shape, color: hat.color });

// ---- the agent map: positions and links

// mapPositions: tiles moved (nodes), the view (zoom, center), or Tidy up (arrange, all).
export const mapPositions = (body) => api('PUT', '/v1/map/positions', body);
export const linkAdd = (a, b) => api('PUT', `/v1/links/${enc(a)}/${enc(b)}`);
export const linkRemove = (a, b) => api('DELETE', `/v1/links/${enc(a)}/${enc(b)}`);

// ---- the CPU guard

export const cpuRelease = () => api('POST', '/admin/v1/cpu/release');
// cpuAgent: slow, full speed... one agent or program (path is the action).
export const cpuAgent = (path, id) => api('POST', `/admin/v1/cpu/${path}/${enc(id)}`);

// ---- the workspace's machines (agentctl machines)

export const machinesInvite = () => api('POST', '/admin/v1/machines/invite', {});
// machinesCheck: the machine at address made this code (its CA matches); the code isn't sent.
export const machinesCheck = (address, code) => api('POST', '/admin/v1/machines/check', { address, code });
export const machinesJoin = (address, code) => api('POST', '/admin/v1/machines/join', { address, code });
// machinesLeave: this machine leaves its workspace; the others are told and forget it.
export const machinesLeave = () => api('POST', '/admin/v1/machines/leave', {});
// machinesRemove: takes another machine out of the workspace (agentctl machines remove): it is
// cut off, every member is told; told: it heard now.
export const machinesRemove = (name) => api('POST', '/admin/v1/machines/remove', { name });

// ---- settings, accounts, projects

export const settingsPatch = (body) => api('PATCH', '/admin/v1/settings', body);
export const cliInstall = (installed) => api('POST', '/admin/v1/cli', { installed });
export const accountDefault = (name) => api('POST', `/admin/v1/accounts/${enc(name)}/default`, {});
export const accountColor = (name, color) => api('POST', `/admin/v1/accounts/${enc(name)}/color`, { color });
export const projectCreate = (body) => api('POST', '/admin/v1/projects', body);
export const projectUpdate = (name, body) => api('POST', `/admin/v1/projects/${enc(name)}/update`, body);
export const projectRemove = (name) => api('POST', `/admin/v1/projects/${enc(name)}/remove`, {});
export const projectStart = (name, body) => api('POST', `/admin/v1/projects/${enc(name)}/start`, body);

// ---- MCP tokens

export const mcpTokenCreate = (name, scope) => api('POST', '/admin/v1/mcp/tokens', { name, scope });
export const mcpTokenRemove = (name) => api('POST', `/admin/v1/mcp/tokens/${enc(name)}/remove`, {});
export const mcpTokenRevoke = (name) => api('POST', `/admin/v1/mcp/tokens/${enc(name)}/revoke`, {});

// ---- boards: devices, ports, firmware, Bluetooth, jobs

// deviceAction: rename, revoke, update... a paired board (action is the path).
export const deviceAction = (id, action, body) => api('POST', `/admin/v1/devices/${enc(id)}/${action}`, body);
export const deviceWifi = (id, ssid, password) => api('POST', `/admin/v1/devices/${enc(id)}/wifi`, { ssid, password });
// portAction: something on a board plugged in over USB (action is the path).
export const portAction = (id, action, body) => api('POST', `/admin/v1/ports/${enc(id)}/${action}`, body);
export const portIdentify = (id) => api('POST', `/admin/v1/ports/${enc(id)}/identify`, {});
export const portFlash = (id, body) => api('POST', `/admin/v1/ports/${enc(id)}/flash`, body);
export const portRegister = (id) => api('POST', `/admin/v1/ports/${enc(id)}/register`, {});
// A firmware file for a board or port (base is its /admin/v1 path): send
// the file, then install what was read from it.
export const firmwareFileSend = (base, file) => upload(`${base}/firmware-file`, file);
export const firmwareFileInstall = (base, body) => api('POST', `${base}/install-file`, body);
export const bluetoothScan = (on) => api('POST', '/admin/v1/bluetooth/scan', { on });
export const bluetoothAdd = (id, scope) => api('POST', `/admin/v1/bluetooth/boards/${enc(id)}/add`, { scope });
export const jobCancel = (id) => api('POST', `/admin/v1/jobs/${enc(id)}/cancel`, {});
export const pair = (name, scope) => api('POST', '/admin/v1/pair', { name, scope });

// ---- the service

export const restart = () => api('POST', '/admin/v1/restart', {});
export const updateCheck = () => api('POST', '/admin/v1/update/check', {});
export const updateApply = () => api('POST', '/admin/v1/update/apply', {});
export const openDataFolder = () => api('POST', '/admin/v1/open-data-folder', {});

// ---- Telegram: one endpoint, an op each (setup, pair, approve, link...)

export const telegram = (op, body = {}) => api('POST', '/admin/v1/telegram', { op, ...body });

// ---- viewing another machine, and this machine's view password

// viewOpen: open a view of another machine with its view password. The
// password goes to this machine's service once, in this request's body,
// and is kept nowhere (not here, not there).
export const viewOpen = (name, password) => api('POST', `/admin/v1/machines/${enc(name)}/view`, { password });
export const viewLeave = (name) => api('POST', `/admin/v1/machines/${enc(name)}/view/leave`, {});
// viewPasswordSet: this machine's view password. current is the one set
// now, needed once one is set (403 without it or with a wrong one).
export const viewPasswordSet = (password, current) => api('POST', '/admin/v1/machines/view-password', current ? { password, current } : { password });
export const viewPasswordClear = (current) => api('POST', '/admin/v1/machines/view-password/clear', { current });
// viewPasswordReset: a new one without the current one, for one that was
// forgotten. Every open view ends, and the machine says so for a day.
export const viewPasswordReset = (password) => api('POST', '/admin/v1/machines/view-password/reset', { password });
// viewsEnd: end that machine's view of this one; no name ends every view.
export const viewsEnd = (name) => api('POST', '/admin/v1/machines/views/end', name ? { name } : {});
