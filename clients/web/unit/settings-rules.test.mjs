// The pure rules General, Updates, Troubleshoot and About use: a board's
// picture (rules/boards.js), the app's update (rules/updates.js), a count as a
// word (rules/formats.js).
//
// Plain Node, no packages and no build step: node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const { boardOf, devBoard } = await import(new URL('rules/boards.js', statics).href);
const { appUpdate, notesLines } = await import(new URL('rules/updates.js', statics).href);
const { say } = await import(new URL('rules/formats.js', statics).href);

test('a board name picks its screen picture', () => {
  const cases = {
    'LilyGO T4-S3': 'lilygo-t4-s3', 't4s3': 'lilygo-t4-s3', 'Waveshare 1.47 strip': 'waveshare-lcd-147',
    'touch AMOLED 1.8': 'waveshare-touch-amoled-18', 'round-21': 'waveshare-touch-lcd-21', 'lcd-28c': 'waveshare-touch-lcd-28c',
    'round 2.8': 'waveshare-touch-lcd-28c', 'square': 'waveshare-touch-lcd-4', 'lcd-4 panel': 'waveshare-touch-lcd-4', 'something else': '', '': '',
  };
  for (const [name, want] of Object.entries(cases)) assert.equal(boardOf(name), want, name);
  assert.equal(boardOf(undefined), '');
  assert.equal(devBoard({ kind: 'serial', board: 'round-28' }), 'waveshare-touch-lcd-28c');
  assert.equal(devBoard({ kind: 'serial', model: 'Touch LCD 4"' }), 'waveshare-touch-lcd-4');
  assert.equal(devBoard({ kind: 'network', board: 'round-28' }), '');
});

test('an app update is out or ready; its notes are six plain lines at most', () => {
  assert.equal(appUpdate({ state: 'ready' }), true);
  assert.equal(appUpdate({ state: 'available' }), true);
  for (const u of [{ state: 'none' }, { state: 'disabled' }, null, undefined]) assert.equal(appUpdate(u), false);
  assert.deepEqual(notesLines('## Notes\n- one\n* two\n\n  three  \n#four\n5\n6\n7'), ['Notes', 'one', 'two', 'three', 'four', '5']);
  assert.deepEqual(notesLines(''), []);
  assert.deepEqual(notesLines(undefined), []);
});

test('a small count reads as a word', () => {
  assert.deepEqual([0, 1, 2, 10, 11].map(say), ['No', 'One', 'Two', 'Ten', '11']);
});
