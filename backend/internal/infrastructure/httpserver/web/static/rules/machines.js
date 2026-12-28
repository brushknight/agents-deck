// The workspace's machines (multi-node), from /admin/v1/machines (ms) and
// the agents in /v1/state: pure functions, no DOM. A deck of one machine
// shows none of this: everything here starts with multiMachine.

import { bySlot } from './deckPages.js';

// multiMachine: the workspace has another machine (or an agent of one is
// on the deck): only then do tiles, rows and Home show machines.
export const multiMachine = (ms, agents) => (ms?.machines || []).length > 0 || (agents || []).some((a) => a.machineTag);

// letterOf: a machine's letter on screen, the first of its name.
export const letterOf = (name) => (name || '?').slice(0, 1).toUpperCase();

// colorOf: a machine's colour number as screens draw it: 0 to 7, anything
// else colour 0 (the boards and the Flutter deck do the same).
export const colorOf = (n) => (Number.isInteger(n) && n >= 0 && n < 8 ? n : 0);

// awayOf: the agent's machine is out of reach: what it shows is its last
// known state.
export const awayOf = (a) => a.reachable === false;

// remoteOf: the agent runs on another machine (its id is <id>@<tag>).
export const remoteOf = (a) => !!a.machineTag;

// machineOf: the machine an agent runs on: its own name, or this machine's.
export const machineOf = (a, ms) => a.machine || ms?.name || '';

// awayWord: what every screen says for a machine that can't be reached:
// the service's word (words.away), never one of the page's own.
export const awayWord = (ms) => ms?.words?.away || '';

// inWorkspace: this machine is in a workspace with others: it is linked
// with another machine, or an introduction to one is under way (a member
// it is joining, or one introduced to it). Then it has a workspace to
// leave rather than one to join. A member only on another machine's list
// doesn't count: that list can outlive a leave.
export const inWorkspace = (ms) => (ms?.machines || []).length > 0
  || (ms?.members || []).some((x) => x.state === 'joining' || x.state === 'expected');

// linkedNone: this machine is linked with no other machine (it may still
// have introductions under way). Leave then only cancels those.
export const linkedNone = (ms) => (ms?.machines || []).length === 0;

// leftToast: what the page says after Leave, from its answer ({left,
// cancelled}): the workspace left, or the introductions cancelled with
// nothing shared emptied.
export const leftToast = (res) => {
  if ((res?.left || []).length) return 'Left the workspace';
  if ((res?.cancelled || []).length) return `Cancelled the introductions with ${res.cancelled.join(', ')}; nothing shared was emptied`;
  return 'This machine isn\'t in a workspace';
};

// removedNote: on this machine's row, who removed it from its workspace and
// when ({ title, text }), from the removal record it took (GET
// /admin/v1/machines "removed"); null when it wasn't removed, or is in a
// workspace again.
export function removedNote(ms, when = (iso) => iso) {
  const r = ms?.removed;
  if (!r?.by || (ms?.machines || []).length) return null;
  const at = r.at ? ` at ${when(r.at)}` : '';
  return { title: 'Removed from the workspace',
    text: `${r.by} removed this machine${at}. Its agents here keep running. To come back, ask a machine in the workspace for a new join code.` };
}

// rttText: a machine's round trip as the list says it ("38 ms"), or ""
// when the service sent no rttMs: it sends none before a heartbeat
// measured it, nor for 0 ms, so the list claims no time it doesn't know.
export const rttText = (m) => (m?.rttMs > 0 ? `${m.rttMs} ms` : '');

// memberNotes: what this machine saw about a machine's CA, newest last,
// with the command that settles it ({ text, cmd }; cmd "" when there is
// nothing to run). when(iso) words a time. From the row's returned,
// conflicts and disputed (GET /admin/v1/machines).
export function memberNotes(row, when = (iso) => iso) {
  const out = [];
  const name = row?.name || '';
  if (row?.held) {
    out.push({ text: `${name} is cut off here (${when(row.held.since)}): ${row.held.because} introduced it and was removed, so it may be ${row.held.because}'s own way back in. If ${name} is yours, let it back; if not, remove it.`, cmd: `agentctl machines confirm ${name}` });
  }
  for (const r of row?.returned || []) {
    out.push({ text: `${name} came back with another CA, introduced by ${r.by} (${when(r.at)}). If you didn't set it up again, take it out:`, cmd: `agentctl machines remove ${name}` });
  }
  if (row?.disputed) {
    out.push({ text: `${name} was offered with two CAs (${when(row.disputed)}): what is written in its name is left out until you keep one. Its CA is on the first line of agentctl machines there; then here:`, cmd: `agentctl machines resolve ${name} --ca <fingerprint>` });
  }
  for (const c of row?.conflicts || []) {
    out.push({ text: `${c.by} sent a record with another CA for ${name} (${fpShort(c.caFingerprint)}), refused (${when(c.at)}). Nothing to do unless ${name} really has a new CA: then remove it and invite it again.`, cmd: '' });
  }
  return out;
}

// machineList: every machine of the workspace, this one first ({ name,
// color, reachable, self, ... }), then the others by name.
export function machineList(ms) {
  if (!ms?.name) return [];
  const others = [...(ms.machines || [])].sort((x, y) => x.name.localeCompare(y.name));
  return [{ name: ms.name, color: ms.color || 0, reachable: true, self: true }, ...others];
}

// machineInfo: one machine by its name ({ name, color, reachable, self });
// for a machine the list doesn't have yet, what its agents say.
export function machineInfo(ms, agents, name) {
  const m = machineList(ms).find((x) => x.name === name);
  if (m) return m;
  const a = (agents || []).find((x) => x.machine === name);
  return { name, color: colorOf(a?.machineColor), reachable: !a || !awayOf(a), self: false };
}

// machineGroups: Home by machine: the agents under the machine they run on,
// this machine first, then the others by name; each in the deck's order.
export function machineGroups(ms, agents) {
  const groups = new Map();
  for (const m of machineList(ms)) groups.set(m.name, { key: `m:${m.name}`, name: m.name, machine: m, agents: [] });
  for (const a of bySlot(agents)) {
    const n = machineOf(a, ms);
    if (!groups.has(n)) groups.set(n, { key: `m:${n}`, name: n, machine: machineInfo(ms, agents, n), agents: [] });
    groups.get(n).agents.push(a);
  }
  return [...groups.values()].filter((g) => g.agents.length);
}

// awayMachines: the machines out of reach now, the latest to go first.
export const awayMachines = (ms) => (ms?.machines || []).filter((m) => !m.reachable)
  .sort((x, y) => Date.parse(y.awaySince || 0) - Date.parse(x.awaySince || 0) || x.name.localeCompare(y.name));

// accountsOn: the Claude accounts a machine's agents run in now, each once,
// by name (so a row doesn't reorder as agents come and go). None with one
// account set up: then agents carry none.
export function accountsOn(ms, agents, name) {
  const names = new Set();
  for (const a of agents || []) if (machineOf(a, ms) === name && a.account?.name) names.add(a.account.name);
  return [...names].sort((x, y) => x.localeCompare(y));
}

// agentsOn: how many agents a machine has on the deck.
export const agentsOn = (ms, agents, name) => (agents || []).filter((a) => machineOf(a, ms) === name).length;

// fpShort: a CA fingerprint as a person compares it: its first 16 hex
// digits in fours ("sha256:4F2A 9C17 B0E3 55D8").
export function fpShort(fp) {
  const hex = (fp || '').replace(/^sha256:/i, '').replace(/[^0-9A-Fa-f]/g, '').slice(0, 16).toUpperCase();
  return hex ? `sha256:${hex.match(/.{1,4}/g).join(' ')}` : '';
}

// cameBack: the machines that were out of reach in before and are back in
// now, with the calls that waited for them then (they went out on the
// way back): [{ name, color, waited }].
export function cameBack(before, now) {
  const was = new Map((before?.machines || []).filter((m) => !m.reachable).map((m) => [m.name, m]));
  return (now?.machines || []).filter((m) => m.reachable && was.has(m.name))
    .map((m) => ({ name: m.name, color: m.color || 0, waited: was.get(m.name).waiting || 0 }));
}

// awayFor: how long a machine has been out of reach, short: "under a
// minute", "12 min", "2 h 5 min", "3 days".
export function awayFor(iso, nowMs = Date.now()) {
  const m = Math.floor(Math.max(0, nowMs - Date.parse(iso || 0)) / 60000);
  if (!iso || !Number.isFinite(m)) return '';
  if (m < 1) return 'under a minute';
  if (m < 60) return `${m} min`;
  if (m < 48 * 60) return `${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ''}`;
  return `${Math.floor(m / 1440)} days`;
}

// removeWhat: what removing machine m does, in plain words, for the second
// press of Remove on its row. m: a row of machineList (not this machine);
// agents: how many of the deck's agents run on it; others: the names of the
// other machines in the workspace (not this one, not m); away: the word for
// a machine that can't be reached.
export function removeWhat(m, agents, others, away = 'out of reach') {
  const leave = agents === 0 ? 'None of its agents are on this deck.'
    : agents === 1 ? `Its 1 agent leaves this deck. It keeps running on ${m.name} itself.`
      : `Its ${agents} agents leave this deck. They keep running on ${m.name} itself.`;
  const told = others.length ? `${others.join(', ')} ${others.length === 1 ? 'is' : 'are'} told` : '';
  if (m.reachable) {
    return [
      `${m.name} is cut off at once: it can no longer reach this workspace.`,
      leave,
      told ? `Every other machine here (${others.join(', ')}) is told.` : '',
      `${m.name} can come back only with a new join code.`,
    ].filter(Boolean);
  }
  return [
    `${m.name} is ${away}. Removing it still works now.`,
    `It is cut off here at once. ${leave}`,
    `${told ? `${told} now. ` : ''}${m.name} learns it was removed when it is next seen, by any machine here.`,
    `${m.name} can come back only with a new join code.`,
  ];
}

// removeDone: the toast after a removal; told: the machine itself heard.
export const removeDone = (name, told) => (told
  ? `Removed ${name}. It heard, and every other machine here is told.`
  : `Removed ${name}. It couldn't be reached: it learns it was removed when it is next seen.`);

// removeError: why Remove didn't remove name, from the error the service
// answered (status, message).
export function removeError(name, e) {
  if (e?.status === 403) return `Only an admin can remove a machine. Run agentctl machines remove ${name} on this machine.`;
  if (e?.status === 404 && /no machine called/.test(e.message || '')) return `${name} is already gone: another machine removed it, or it left. The list is up to date now.`;
  return e?.message || 'the service didn\'t answer';
}
