// The agent map's rules (rules/map*.js, rules/halfChroma.js) are pure
// functions: they load and run in plain Node, with no DOM.
//
//   node --test clients/web/unit/*.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';

const statics = new URL('../../../backend/internal/infrastructure/httpserver/web/static/', import.meta.url);
const load = (p) => import(new URL(p, statics).href);
const { dim, halfRGB } = await load('rules/halfChroma.js');
const { lookOf, tagOf, FILTERS } = await load('rules/mapLook.js');
const { sameLink, linkedLines, sideAt, freeRoute, TELL } = await load('rules/mapLinks.js');
const { onGrid, freeSpot, trainOf, cometMs, busyness, pipePath, pipeDist } = await load('rules/mapPipes.js');
const { TAG_COLORS, MOTION } = await load('art/mapArt.js');

test('half chroma keeps greys and halves colours', () => {
  assert.equal(dim('#808080'), '#808080');
  assert.equal(dim('url(#a) #FF4D00'), `url(#a) ${dim('#FF4D00')}`);
  assert.notEqual(dim('#FF4D00'), '#FF4D00');
  assert.equal(dim('rgba(255, 255, 255, 0.12)'), 'rgba(255, 255, 255, 0.12)');
  assert.deepEqual(halfRGB([0, 0, 0]), [0, 0, 0]);
});

test('an agent\'s look and tag on the map', () => {
  assert.equal(lookOf({ status: 'exited' }), 'gone');
  assert.equal(lookOf({ status: 'idle' }), 'half');
  assert.equal(lookOf({ status: 'idle', unseen: true }), 'vivid');
  assert.equal(FILTERS.error({ status: 'error' }), true);
  const [name, color] = tagOf({ project: { name: 'billing' } }, true, TAG_COLORS);
  assert.equal(name, 'billing');
  assert.ok(TAG_COLORS.includes(color));
  assert.deepEqual(tagOf({ project: { name: 'Billing' } }, true, TAG_COLORS), ['Billing', color]);
  assert.deepEqual(tagOf({ cwd: '/work/site/' }, false, TAG_COLORS)[0], 'site');
  assert.deepEqual(tagOf({ cwd: '/work/site/' }, true, TAG_COLORS), ['', '']);
});

test('links: either way round, in the server\'s order', () => {
  assert.ok(sameLink({ a: 'x', b: 'y' }, { a: 'y', b: 'x' }));
  assert.deepEqual(linkedLines([['b', 'c']], 'z', 'a'), [['a', 'z'], ['b', 'c']]);
  assert.equal(sideAt({ x: 60, y: 0 }, { x: 0, y: 0 }), 't');
  assert.equal(freeRoute({ x: 0, y: 0 }, 'b', { x: 100, y: 100 }).pts.length, 4);
  assert.equal(TELL.name('x'.repeat(70), 'a1').length, 60 + ' (agent a1)'.length);
});

test('pipes, comets and dropping a tile', () => {
  const p = { pts: [{ x: 0, y: 0 }, { x: 0, y: 100 }, { x: 100, y: 100 }], radii: [], a: 'a', b: 'b' };
  assert.ok(pipePath(p).len < 200 && pipePath(p).len > 180);
  assert.ok(pipeDist(p, { x: 0, y: 50 }) < 0.001);
  assert.deepEqual([1, 2, 5, 6].map(trainOf), [1, 2, 2, 3]);
  assert.equal(cometMs(128, MOTION.comet), 1000);
  assert.equal(busyness([{ from: 'a', to: 'b', count1h: 2 }, { from: 'b', to: 'a', count1h: 3 }], 'a', 'b'), 5);
  assert.equal(onGrid(0), 12);
  const moved = [{ id: 'm', x: 0, y: 0 }], other = [{ id: 'o', x: 300, y: 0 }];
  assert.deepEqual(freeSpot(moved, other, { x: 24, y: 0 }), { x: 24, y: 0 });
  const d = freeSpot(moved, other, { x: 300, y: 0 });
  assert.notDeepEqual(d, { x: 300, y: 0 });
});
