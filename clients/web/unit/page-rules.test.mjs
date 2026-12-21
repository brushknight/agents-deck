// The pure rules Agents, Start an agent, Telegram and Network use: a
// project's folders (rules/projects.js), a paired device's scope
// (rules/scopes.js), how a board is connected (rules/links.js) and the names
// and states of a Telegram bridge and its chats (rules/telegram.js).
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { projFolders, inProject, lastPart } = await import(new URL('rules/projects.js', statics).href);
const { scopeWords, scopeLower } = await import(new URL('rules/scopes.js', statics).href);
const { linkStates } = await import(new URL('rules/links.js', statics).href);
const tg = await import(new URL('rules/telegram.js', statics).href);
const { restartOf, restartSaid } = await import(new URL('rules/agent.js', statics).href);

test('a project has its folders, and an agent is in it by the service or by its folder', () => {
  assert.deepEqual(projFolders({ paths: ['/a', '/b'], folders: ['~/a'] }), ['/a', '/b']);
  assert.deepEqual(projFolders({ folders: ['~/a'] }), ['~/a']);
  assert.deepEqual(projFolders({ folder: '~/a' }), ['~/a']);
  assert.deepEqual(projFolders({}), []);
  const p = { id: 'p1', paths: ['/srv/shop'] };
  assert.equal(inProject({ project: { id: 'p1' }, cwd: '/elsewhere' }, p), true);
  assert.equal(inProject({ project: { id: 'p2' }, cwd: '/srv/shop' }, p), false);
  assert.equal(inProject({ cwd: '/srv/shop' }, p), true);
  assert.equal(inProject({ cwd: '/srv/other' }, p), false);
  assert.equal(lastPart('/srv/shop/'), 'shop');
});

test('a scope reads as what the device may do', () => {
  assert.equal(scopeWords('view'), 'Look only');
  assert.equal(scopeWords('act'), 'Can answer');
  assert.equal(scopeLower('admin'), 'can manage');
  assert.equal(scopeWords('other'), 'other');
});

test('a board shows USB, Wi-Fi and Bluetooth with their states', () => {
  const usb = linkStates({ online: true, connection: 'usb', port: '/dev/cu.usbmodem1', wifi: { ssid: 'Home' }, hasBluetooth: true, bluetooth: true, bleState: 'bonding' });
  assert.deepEqual(usb, { usb: ['on', 'in use', 'cu.usbmodem1'], wifi: ['sb', 'standby', 'Home'], bluetooth: ['sb', 'standby', 'bonding'] });
  const lanes = linkStates({ online: true, connection: 'wifi', uplinks: [{ via: 'usb', state: 'not used' }, { via: 'wifi', state: 'in use' }] });
  assert.deepEqual(lanes, { usb: ['off', 'off', null], wifi: ['on', 'in use', null] });
  assert.deepEqual(linkStates({ online: false, connection: 'usb', canWifi: false }), { usb: ['off', 'unplugged', ''] });
});

test('Telegram names bridges, chats and senders', () => {
  const agents = [{ id: 'a1', title: 'checkout-api', status: 'running' }, { id: 'a2', title: 'old', status: 'exited' }];
  const telegram = { bridges: [{ id: 'b1', on: true, agent: 'gone', agentTitle: 'docs' }, { id: 'b2', on: false }, { id: 'b3', held: 2 }] };
  assert.deepEqual(tg.tgBridgesOf(telegram).map((b) => b.id), ['b1', 'b3']);
  assert.equal(tg.tgNameIn(agents, telegram, 'a1'), 'checkout-api');
  assert.equal(tg.tgNameIn(agents, telegram, 'gone'), 'docs');
  assert.equal(tg.tgNameCapIn(agents, telegram, 'nobody'), 'The linked agent');
  assert.equal(tg.tgEndedIn(agents, { agent: 'a2' }), true);
  assert.equal(tg.tgOpenIn(agents, { agent: 'a1' }), true);
  assert.equal(tg.tgShowCode('ABCD1234'), 'ABCD-1234');
  assert.equal(tg.tgShowCode('ABC'), 'ABC');
  assert.equal(tg.tgBot({ id: 'b1' }), 'b1');
  assert.equal(tg.tgUser({ userName: '12345' }), 'your Telegram account');
  assert.equal(tg.tgUser({ userName: 'Robin' }), 'Robin');
  assert.equal(tg.tgChatName({ kind: 'dm' }), 'Direct chat');
  assert.equal(tg.tgChatName({ kind: 'group', chatId: -5 }), '-5');
  assert.equal(tg.tgCantSee({ kind: 'group', readState: 'some' }), true);
  assert.equal(tg.tgCantSee({ kind: 'dm' }), false);
  assert.equal(tg.tgChatEndedIn(agents, { agent: 'a2' }), true);
  assert.equal(tg.tgChatAgentIn(agents, { agent: 'x', agentTitle: 'was' }), 'was');
  assert.equal(tg.tgTries(1), '1 try');
  assert.equal(tg.tgTries(520), '500+ tries');
  assert.deepEqual(tg.tgWho({ key: 'chat:9', name: 'Eve' }), { kind: 'group', id: '9', name: 'Eve' });
  const chats = tg.tgChats({ userId: 1, chats: [
    { chatId: 1, kind: 'dm', approval: 'approved' }, { chatId: 2, kind: 'dm', approval: 'approved' }, { chatId: -3, kind: 'group', approval: 'pending' },
  ] });
  assert.deepEqual(chats.map((c) => c.chatId), [-3, 1]);
});

test('Restart shows for a Claude agent the deck started, and asks twice while it works or asks', () => {
  assert.equal(restartOf({ tool: 'claude', status: 'idle' }), 'idle');
  assert.equal(restartOf({ tool: 'claude', status: 'error' }), 'idle');
  assert.equal(restartOf({ tool: 'claude', status: 'running' }), 'busy');
  assert.equal(restartOf({ tool: 'claude', status: 'waiting' }), 'busy');
  assert.equal(restartOf({ tool: 'claude', status: 'starting' }), 'wait');
  assert.equal(restartOf({ tool: 'claude', status: 'exited' }), '');
  assert.equal(restartOf({ tool: 'claude', status: 'idle', external: true }), '');
  assert.equal(restartOf({ tool: 'claude', status: 'idle', app: 'Orca' }), '');
  assert.equal(restartOf({ tool: 'codex', status: 'idle' }), '');
  assert.equal(restartOf({ tool: 'shell', status: 'idle' }), '');
});

test('a restart result reads as what happened', () => {
  assert.equal(restartSaid({ result: 'restarted' }).bad, false);
  assert.equal(restartSaid({ result: 'restarting' }).bad, false);
  assert.deepEqual(restartSaid({ result: 'skipped', reason: 'busy: starting' }), { text: 'Not restarted: busy: starting', bad: true });
  assert.deepEqual(restartSaid({ result: 'failed', reason: 'no session to resume' }), { text: "Restart didn't work: no session to resume", bad: true });
});
