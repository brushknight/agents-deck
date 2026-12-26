package web_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
)

// The comets' routes (rules/mapPipes.js trafficPipes): a linked pair's comets take the
// link's line, so no route of its own; an unlinked pair gets a route of its
// own between its two tiles, from the sender, never through a third agent;
// an unknown sender gets a "?".
func TestMapTraffic(t *testing.T) {
	runJSCheck(t, trafficCheck, "rules/mapPipes.js", "rules/mapRouter.js")
}

const trafficCheck = `
import { pipeRouter } from './rules/mapRouter.js';
import { trafficPipes } from './rules/mapPipes.js';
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

// The line a link being drawn previews (rules/mapLinks.js linkedLines, sideAt): laid with
// the other lines in the order the server has them once the link is made, so
// the preview is the line the link gets, and the dots lit are the ones that
// line leaves and goes into. The server's order comes from the links book.
func TestMapLinkPreview(t *testing.T) {
	have := [][2]string{{"wl0010", "wf0011"}, {"gl0001", "ga0002"}, {"bs0009", "gl0001"}, {"rb0013", "rs0014"}, {"bs0009", "wl0010"}}
	adds := [][2]string{{"wf0011", "rs0014"}, {"gp0008", "gl0001"}, {"ga0002", "bs0009"}}
	var cases []string
	for _, add := range adds {
		book, _ := links.Open("")
		for _, l := range have {
			if _, err := book.Link(l[0], l[1]); err != nil {
				t.Fatal(err)
			}
		}
		before := book.All()
		if _, err := book.Link(add[0], add[1]); err != nil {
			t.Fatal(err)
		}
		c, _ := json.Marshal(map[string]any{"before": before, "add": add, "after": book.All()})
		cases = append(cases, string(c))
	}
	runJSCheck(t, strings.Replace(previewCheck, "CASES", "["+strings.Join(cases, ",")+"]", 1), "rules/mapLinks.js", "rules/mapRouter.js")
}

const previewCheck = `
import { pipeRouter } from './rules/mapRouter.js';
import { linkedLines, sideAt } from './rules/mapLinks.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120;
const node = (id, x, y) => ({ id, x, y });
const at = new Map([
  node('bs0009', -564, 12), node('gl0001', -132, 12), node('ga0002', -348, 204), node('gp0008', 12, 396),
  node('rb0013', 372, 12), node('rs0014', 372, 204), node('wl0010', -60, 684), node('wf0011', -132, 876),
].map((n) => [n.id, n]));
for (const { before, add, after } of CASES) {
  const [x, y] = add;
  const got = linkedLines(before, x, y);
  if (JSON.stringify(got) !== JSON.stringify(after)) fail(x + '-' + y + ': previewed with ' + JSON.stringify(got) + ', the server has ' + JSON.stringify(after));
  const p = pipeRouter.layPipes(got, at).find((q) => q.a === x && q.b === y || q.a === y && q.b === x);
  for (const [q, n] of [[p.pts[0], at.get(p.a)], [p.pts[p.pts.length - 1], at.get(p.b)]]) {
    const s = sideAt(q, n);
    const on = s === 't' ? Math.abs(q.y - n.y) < 0.5 : s === 'b' ? Math.abs(q.y - n.y - T) < 0.5 : s === 'l' ? Math.abs(q.x - n.x) < 0.5 : Math.abs(q.x - n.x - T) < 0.5;
    if (!on) fail(x + '-' + y + ': ' + JSON.stringify(q) + ' is not on the ' + s + ' edge of ' + n.id);
  }
}
// A line being moved goes, and the new one takes its place.
const moved = linkedLines([['a1', 'b1'], ['a1', 'c1']], 'c1', 'b1', { a: 'b1', b: 'a1' });
if (JSON.stringify(moved) !== JSON.stringify([['a1', 'c1'], ['b1', 'c1']])) fail('moving a line: ' + JSON.stringify(moved));
console.log(process.exitCode ? 'FAIL' : 'ok');
`
