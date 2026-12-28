// The rules Home, an agent's page and Machines use for the workspace's
// machines (rules/machines.js), and the needs-you rule for an agent whose
// machine is out of reach (rules/agent.js: it still needs you). Made-up machines and agents.
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const m = await import(new URL('rules/machines.js', statics).href);
const { asksYou, onNeedsYouScreen } = await import(new URL('rules/agent.js', statics).href);

const ms = {
  enabled: true, name: 'studio', color: 1, words: { away: 'out of reach' },
  machines: [
    { name: 'attic', color: 0, reachable: false, awaySince: '2026-12-26T10:31:00Z', waiting: 3 },
    { name: 'garage', color: 4, reachable: true },
  ],
};
const agents = [
  { id: 'a1', slot: 0, machine: 'studio', machineColor: 1, status: 'idle', account: { name: 'work' } },
  { id: 'b1@a', slot: 1, machine: 'attic', machineTag: 'a', machineColor: 0, reachable: false, status: 'waiting', account: { name: 'personal' } },
  { id: 'a2', slot: 2, machine: 'studio', machineColor: 1, status: 'running', account: { name: 'personal' } },
  { id: 'a3', slot: 3, machine: 'studio', machineColor: 1, status: 'running', account: { name: 'work' } },
];

test('machines show only once the workspace has another machine', () => {
  assert.equal(m.multiMachine({ name: 'studio', machines: [] }, [{ id: 'a1' }]), false);
  assert.equal(m.multiMachine(null, [{ id: 'a1' }]), false);
  assert.equal(m.multiMachine(ms, []), true);
  assert.equal(m.multiMachine(null, [{ id: 'x@a', machineTag: 'a' }]), true);
});

test('in a workspace: it knows another machine', () => {
  assert.equal(m.inWorkspace(null), false);
  assert.equal(m.inWorkspace({ name: 'studio', machines: [] }), false);
  assert.equal(m.inWorkspace(ms), true);
  // An introduction under way counts; a record on another machine's list alone doesn't.
  assert.equal(m.inWorkspace({ name: 'studio', machines: [], members: [{ name: 'loft', state: 'joining', by: 'attic' }] }), true);
  assert.equal(m.inWorkspace({ name: 'studio', machines: [], members: [{ name: 'loft', state: 'expected', by: 'attic' }] }), true);
  assert.equal(m.inWorkspace({ name: 'studio', machines: [], members: [{ name: 'loft', state: 'member' }] }), false);
});

test('Leave on a machine linked with none only cancels its introductions, and says so', () => {
  assert.equal(m.linkedNone({ name: 'studio', machines: [], members: [{ name: 'loft', state: 'joining', by: 'attic' }] }), true);
  assert.equal(m.linkedNone(ms), false);
  assert.equal(m.leftToast({ left: ['attic'] }), 'Left the workspace');
  assert.equal(m.leftToast({ left: [], cancelled: ['loft'] }), 'Cancelled the introductions with loft; nothing shared was emptied');
  assert.equal(m.leftToast({ left: [] }), 'This machine isn\'t in a workspace');
});

test('a round trip only once it was measured', () => {
  assert.equal(m.rttText({ rttMs: 38 }), '38 ms');
  assert.equal(m.rttText({}), '', 'not measured (or 0 ms) claimed a time');
  assert.equal(m.rttText({ rttMs: 0 }), '');
});

test('notes on a machine\'s CA, each with what to run', () => {
  assert.deepEqual(m.memberNotes({ name: 'loft' }), []);
  const ns = m.memberNotes({
    name: 'loft',
    returned: [{ by: 'attic', caFingerprint: 'sha256:aa', wasCA: 'sha256:bb', at: 'T1' }],
    disputed: 'T2',
    conflicts: [{ by: 'garage', caFingerprint: 'sha256:4f2a9c17b0e355d8ff', at: 'T3' }],
  }, (iso) => `at ${iso}`);
  assert.equal(ns.length, 3);
  assert.match(ns[0].text, /^loft came back with another CA, introduced by attic \(at T1\)/);
  assert.equal(ns[0].cmd, 'agentctl machines remove loft');
  assert.match(ns[1].text, /two CAs \(at T2\)/);
  assert.equal(ns[1].cmd, 'agentctl machines resolve loft --ca <fingerprint>');
  assert.match(ns[2].text, /garage sent a record with another CA for loft \(sha256:4F2A 9C17 B0E3 55D8\), refused \(at T3\)/);
  assert.equal(ns[2].cmd, '');
});

test('a held machine says who brought it in, with the command that lets it back', () => {
  const ns = m.memberNotes({ name: 'build-2', held: { because: 'attic', since: 'T1', scope: 'admin' } }, (iso) => `at ${iso}`);
  assert.equal(ns.length, 1);
  assert.match(ns[0].text, /^build-2 is cut off here \(at T1\): attic introduced it and was removed/);
  assert.match(ns[0].text, /If build-2 is yours, let it back; if not, remove it\.$/);
  assert.equal(ns[0].cmd, 'agentctl machines confirm build-2');
});

test('a machine is its letter, and the service says the away word', () => {
  assert.equal(m.letterOf('home-1'), 'H');
  assert.equal(m.letterOf(''), '?');
  assert.equal(m.awayWord(ms), 'out of reach');
  assert.equal(m.awayWord(null), '');
});

test('the list: this machine first, then the others by name', () => {
  assert.deepEqual(m.machineList(ms).map((x) => [x.name, x.color, x.reachable]), [['studio', 1, true], ['attic', 0, false], ['garage', 4, true]]);
  assert.deepEqual(m.machineList({ enabled: false }), []);
});

test('By machine: a group per machine with agents, in the list order', () => {
  const gs = m.machineGroups(ms, agents);
  assert.deepEqual(gs.map((g) => [g.key, g.agents.map((a) => a.id)]), [['m:studio', ['a1', 'a2', 'a3']], ['m:attic', ['b1@a']]]);
  assert.equal(gs[1].machine.reachable, false);
});

test('away machines, accounts and agents per machine', () => {
  assert.deepEqual(m.awayMachines(ms).map((x) => x.name), ['attic']);
  assert.deepEqual(m.accountsOn(ms, agents, 'studio'), ['personal', 'work']);
  assert.deepEqual(m.accountsOn(ms, [...agents].reverse(), 'studio'), ['personal', 'work']);
  assert.deepEqual(m.accountsOn(ms, agents, 'garage'), []);
  assert.equal(m.agentsOn(ms, agents, 'studio'), 3);
});

test('a machine that came back, with the calls that waited for it', () => {
  const after = { ...ms, machines: [{ name: 'attic', color: 0, reachable: true, waiting: 0 }, ms.machines[1]] };
  assert.deepEqual(m.cameBack(ms, after), [{ name: 'attic', color: 0, waited: 3 }]);
  assert.deepEqual(m.cameBack(after, after), []);
  assert.deepEqual(m.cameBack(null, after), []);
});

test('a fingerprint in fours, and how long a machine has been away', () => {
  assert.equal(m.fpShort('sha256:4f2a9c17b0e355d8aaaa'), 'sha256:4F2A 9C17 B0E3 55D8');
  assert.equal(m.fpShort(''), '');
  const at = Date.parse('2026-12-26T10:31:00Z');
  assert.equal(m.awayFor('2026-12-26T10:31:00Z', at + 30e3), 'under a minute');
  assert.equal(m.awayFor('2026-12-26T10:31:00Z', at + 12 * 60e3), '12 min');
  assert.equal(m.awayFor('2026-12-26T10:31:00Z', at + 125 * 60e3), '2 h 5 min');
});

test('an agent whose machine is out of reach still needs you', () => {
  // It stays in Needs you and the count, with its machine's letter grey,
  // so a waiting question is never out of sight (testdata/ui covers it too).
  assert.equal(asksYou(agents[1]), true);
  assert.equal(onNeedsYouScreen(agents[1]), true);
  assert.equal(asksYou({ status: 'waiting' }), true); // older services send no reachable
});
