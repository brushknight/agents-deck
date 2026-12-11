package web_test

import "testing"

// The comets' routes (map.js trafficPipes): a linked pair's comets take the
// link's line, so no route of its own; an unlinked pair gets a route of its
// own between its two tiles, from the sender, never through a third agent;
// an unknown sender gets a "?".
func TestMapTraffic(t *testing.T) { runJSCheck(t, trafficCheck, "map.js", "map-router.js") }

const trafficCheck = `
import { pipeRouter } from './map-router.js';
import { trafficPipes } from './map.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120, TAG = 24;
const node = (id, x, y) => ({ id, x, y });
const through = (u, v, n) => Math.max(u.x, v.x) > n.x + 1 && Math.min(u.x, v.x) < n.x + T - 1 && Math.max(u.y, v.y) > n.y - TAG + 1 && Math.min(u.y, v.y) < n.y + T - 1;
// A lead linked with two agents below it; a fourth agent, not linked, further along.
const nodes = [node('top', 180, 12), node('r1', 12, 396), node('r2', 348, 396), node('far', 684, 396)];
const at = new Map(nodes.map((n) => [n.id, n]));
const lines = [['top', 'r1'], ['top', 'r2']];
const hier = pipeRouter.layPipes(lines, at);
const traffic = [
  { from: 'top', to: 'r1', count1h: 1 },   // linked: along the link's line
  { from: 'r2', to: 'r1', count1h: 2 },    // both linked with top, not with each other
  { from: 'far', to: 'r2', count1h: 1 },   // not linked at all
  { from: 'unknown', to: 'r1', count1h: 1 },
];
const out = trafficPipes({ nodes, lines, traffic }, at, hier);
const find = (a, b) => out.find((p) => p.a === a && p.b === b || p.a === b && p.b === a);
if (find('top', 'r1')) fail('a linked pair got a route of its own: ' + JSON.stringify(find('top', 'r1')));
for (const [a, b] of [['r2', 'r1'], ['far', 'r2']]) {
  const p = find(a, b);
  if (!p) { fail('no route ' + a + ' to ' + b); continue; }
  if (p.a !== a) fail(a + '-' + b + ': starts at ' + p.a + ', not the sender ' + a);
  // Its own route, between the two tiles: it never reaches a third agent's tile.
  for (let i = 1; i < p.pts.length; i++) for (const n of nodes) {
    if (n.id !== p.a && n.id !== p.b && through(p.pts[i - 1], p.pts[i], n)) fail(a + '-' + b + ' runs through ' + n.id);
  }
  if (p.pts.some((q) => q.y < 396 - 1)) fail(a + '-' + b + ': climbs above the two tiles (by a third agent?): ' + JSON.stringify(p.pts));
}
if (!out.some((p) => p.unknown && p.b === 'r1')) fail('no "?" for the unknown sender');
console.log(process.exitCode ? 'FAIL' : 'ok');
`
