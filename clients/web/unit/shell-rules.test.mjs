// The pure rules the shell and Home's cards use: the CPU guard's words
// (rules/cpu.js) and what needs you in Telegram (rules/telegram.js).
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { machineOf, cpuOf, limitSays, cpuSecond, minutesSince } = await import(new URL('rules/cpu.js', statics).href);
const { tgNeedsOf, tgNeedCountOf } = await import(new URL('rules/telegram.js', statics).href);

test('the computer is a Mac on macOS, and the guard reads only while it is on', () => {
  assert.equal(machineOf({ platform: 'darwin/arm64' }), 'Mac');
  assert.equal(machineOf({ platform: 'linux/amd64' }), 'computer');
  assert.equal(machineOf(null), 'computer');
  assert.equal(cpuOf({ cpu: { available: false, percent: 50 } }), null);
  assert.equal(cpuOf(null), null);
  assert.deepEqual(cpuOf({ cpu: { available: true, percent: 50 } }), { available: true, percent: 50 });
});

test('the limit says where it comes from, and the strip its second line', () => {
  assert.equal(limitSays({ limit: 80, limitFrom: 'limit' }), 'Your limit is 80%.');
  assert.equal(limitSays({ limit: 60, limitFrom: 'override', by: 'mcp:claude' }), 'Your limit is 60%, set by mcp:claude.');
  assert.equal(limitSays({ limit: 60, limitFrom: 'override' }), 'Your limit is 60%, set by hand.');
  assert.match(limitSays({ limit: 50, limitFrom: 'schedule', until: new Date().toISOString() }), /^Your limit is 50% until \d\d:\d\d, from the schedule\.$/);
  assert.equal(cpuSecond({ busy: true }, 'Mac'), 'Mac busy');
  assert.equal(cpuSecond({ busy: true }, 'computer'), 'busy');
  assert.equal(cpuSecond({ limit: 60, limitFrom: 'override' }, 'Mac'), 'limit 60%');
  assert.equal(cpuSecond({ limit: 80, scheduled: true }, 'Mac'), 'limit 80%');
  assert.equal(cpuSecond({ limit: 80 }, 'Mac'), 'calm');
  assert.equal(minutesSince(new Date().toISOString()), '1 minute');
  assert.equal(minutesSince(new Date(Date.now() - 5 * 60000).toISOString()), '5 minutes');
});

test('what needs you in Telegram: chats waiting and alerts, oldest first; the count from the state', () => {
  const telegram = { bridges: [
    { id: 'b1', chats: [{ chatId: 1, approval: 'approved' }, { chatId: 2, approval: 'pending', requestedAt: '2026-01-01T10:02:00Z' }], alerts: [{ key: 'bot', alertAt: '2026-01-01T10:01:00Z' }] },
    { id: 'b2' },
  ] };
  assert.deepEqual(tgNeedsOf(telegram).map((n) => (n.c ? `chat ${n.c.chatId}` : `alert ${n.x.key}`)), ['alert bot', 'chat 2']);
  assert.deepEqual(tgNeedsOf(null), []);
  assert.equal(tgNeedCountOf({ notices: [{ count: 2 }, { count: 1 }, {}] }), 3);
  assert.equal(tgNeedCountOf(null), 0);
});
