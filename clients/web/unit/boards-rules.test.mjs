// The pure rules the Boards pages use: how a board reaches this computer
// (rules/links.js), its firmware (rules/firmware.js), the magic trick's parts
// (rules/magic.js), a port in words and an update ready (rules/boards.js).
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { linkStates } = await import(new URL('rules/links.js', statics).href);
const { fwText, newerVersion, firmwareOffers, deviceFileTarget, portFileTarget } = await import(new URL('rules/firmware.js', statics).href);
const { roleOf, withRole } = await import(new URL('rules/magic.js', statics).href);
const { hasUpdate, portWords } = await import(new URL('rules/boards.js', statics).href);
const { mb } = await import(new URL('rules/formats.js', statics).href);

test('a board on USB with Wi-Fi standing by and Bluetooth not linked', () => {
  const st = linkStates({ online: true, connection: 'usb', port: '/dev/cu.x', wifi: { ssid: 'Shed' }, hasBluetooth: true, uplinks: [{ via: 'usb', state: 'in use' }] });
  assert.deepEqual(st, { usb: ['on', 'in use', 'cu.x'], wifi: ['sb', 'standby', 'Shed'], bluetooth: ['off', 'not linked', null] });
  assert.deepEqual(linkStates({ online: false, canWifi: false }), { usb: ['off', 'unplugged', null] });
});

test('newer versions by semver precedence', () => {
  assert.equal(newerVersion('0.2.0-dev.10', '0.2.0-dev.7'), true);
  assert.equal(newerVersion('0.2.0', '0.2.0-dev.7'), true);
  assert.equal(newerVersion('0.1.1', '0.2.0-dev.1'), false);
  assert.equal(newerVersion('v1.0.0', '0.9.9'), true);
  assert.equal(newerVersion('nope', '0.1.0'), false);
});

test('what fits a new board: the release, or a newer build made here', () => {
  const id = { releaseKey: true, candidates: [{ board: 'a', version: '0.2.0' }, { board: 'b', version: '0.2.0' }], local: [{ board: 'b', version: '0.3.0-dev.1' }, { board: 'c', version: '0.1.0' }] };
  assert.deepEqual(firmwareOffers(id).map((o) => [o.board, o.source, o.version]), [['a', 'release', '0.2.0'], ['b', 'local', '0.3.0-dev.1'], ['c', 'local', '0.1.0']]);
  assert.deepEqual(firmwareOffers({ ...id, releaseKey: false }).map((o) => o.board), ['b', 'c']);
});

test('firmware words, file targets, sizes', () => {
  assert.equal(fwText({ state: 'current', latest: '0.2.0' }), 'Up to date · 0.2.0 is the latest release');
  assert.equal(fwText({ state: 'update', ready: true, text: 'out', note: 'over USB' }), 'out · over USB');
  assert.equal(deviceFileTarget({ id: 'a b', name: 'Desk', model: 'Round', firmware: '0.1.0' }).base, '/admin/v1/devices/a%20b');
  assert.equal(portFileTarget({ id: 'cu.x' }, { chip: 'ESP32-S3', flashSize: 16777216 }).about, 'ESP32-S3 · 16 MB flash on USB port cu.x · no agents deck firmware yet');
  assert.equal(mb(1000), '0.1');
  assert.equal(mb(1572864), '1.5');
});

test('one giver and one receiver; the trick needs both', () => {
  const m = { on: true, giver: 'g', receiver: 'r' };
  assert.equal(roleOf(m, { id: 'g' }), 'giver');
  assert.equal(roleOf(null, { id: 'g' }), '');
  assert.deepEqual(withRole(m, { id: 'r' }, 'giver'), { on: false, giver: 'r', receiver: '' });
  assert.deepEqual(withRole(m, { id: 'x' }, 'receiver'), { on: true, giver: 'g', receiver: 'x' });
});

test('a port in words, an update ready', () => {
  assert.equal(portWords({ likely: 'esp32-usb' }), 'looks like an ESP32-S3');
  assert.equal(portWords({ likelyName: 'CH340' }), 'looks like an ESP32 board (CH340)');
  assert.equal(portWords({}), 'a USB serial port');
  assert.equal(hasUpdate({ status: { state: 'local', ready: true } }), true);
  assert.equal(!!hasUpdate({ status: { state: 'update', ready: false } }), false);
});
