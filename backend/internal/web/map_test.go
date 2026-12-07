package web_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/web"
)

// The map's lines (map.js pipeRouter), run in node when it is installed:
// one pipe per link, from the upper tile into the lower one's,
// square runs only, and none through another tile or its tag. The cases the
// links make: an agent linked with several above it, one agent everyone
// links with (more than a bundle's 11 lanes), and links between agents of
// the same rank, side by side and a row apart.
func TestMapLines(t *testing.T) { runMapCheck(t, linesCheck) }

// The comets' routes (map.js trafficPipes): a linked pair's comets take the
// link's line, so no route of its own; an unlinked pair gets a route of its
// own between its two tiles, from the sender, never through a third agent
// (no ride via an agent above both); an unknown sender gets a "?".
func TestMapTraffic(t *testing.T) { runMapCheck(t, trafficCheck) }

func runMapCheck(t *testing.T, check string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	b, err := fs.ReadFile(web.Static(), "map.js")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"map.js": string(b), "package.json": `{"type": "module"}`, "check.js": check}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(node, filepath.Join(dir, "check.js")).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

const linesCheck = `
import { pipeRouter } from './map.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120, TAG = 24; // a tile, and its project tag over it (6 up, 18 high)
const node = (id, x, y, rank = 50) => ({ id, x, y, rank, stuck: false });
// on: whether a point is on the edge of a tile.
const on = (p, n) => (Math.abs(p.y - n.y) < 1 || Math.abs(p.y - n.y - T) < 1) && p.x >= n.x - 1 && p.x <= n.x + T + 1
  || (Math.abs(p.x - n.x) < 1 || Math.abs(p.x - n.x - T) < 1) && p.y >= n.y - 1 && p.y <= n.y + T + 1;
// through: whether a straight run from u to v goes inside a tile (or its tag).
const through = (u, v, n) => Math.max(u.x, v.x) > n.x + 1 && Math.min(u.x, v.x) < n.x + T - 1 && Math.max(u.y, v.y) > n.y - TAG + 1 && Math.min(u.y, v.y) < n.y + T - 1;
function check(name, nodes, lines) {
  const at = new Map(nodes.map((n) => [n.id, n]));
  const pipes = pipeRouter.layPipes(lines, at);
  if (pipes.length !== lines.length) fail(name + ': ' + pipes.length + ' pipes for ' + lines.length + ' links');
  for (const [x, y] of lines) {
    // The router lays a line from the tile higher on the map, whatever order it came in.
    const p = pipes.find((q) => q.a === x && q.b === y || q.a === y && q.b === x);
    if (!p) { fail(name + ': no pipe ' + x + ' to ' + y); continue; }
    const a = p.a, b = p.b;
    const first = p.pts[0], last = p.pts[p.pts.length - 1];
    if (!on(first, at.get(a))) fail(name + ': ' + a + '-' + b + ' starts off ' + a + ': ' + JSON.stringify(first));
    if (!on(last, at.get(b))) fail(name + ': ' + a + '-' + b + ' ends off ' + b + ': ' + JSON.stringify(last));
    for (let i = 1; i < p.pts.length; i++) for (const n of nodes) {
      if (n.id === a || n.id === b) continue;
      if (through(p.pts[i - 1], p.pts[i], n)) fail(name + ': ' + a + '-' + b + ' runs through ' + n.id);
    }
    for (let i = 1; i < p.pts.length; i++) { const u = p.pts[i - 1], v = p.pts[i]; if (Math.abs(u.x - v.x) > 0.5 && Math.abs(u.y - v.y) > 0.5) fail(name + ': ' + a + '-' + b + ' has a slanted run'); }
  }
  return pipes;
}
// A tile with several links above: three higher agents in a row, one lower agent under the middle.
check('several above', [node('h1', -156, 12), node('h2', 12, 12), node('h3', 180, 12), node('lo', 12, 228)],
  [['h1', 'lo'], ['h2', 'lo'], ['h3', 'lo']]);
// One agent everyone links to: 14 agents under one, in two rows, more than a bundle's 11 lanes.
const hub = [node('top', 516, -204)];
for (let i = 0; i < 14; i++) hub.push(node('a' + i, (i % 7) * 168, 12 + Math.floor(i / 7) * 192));
const hp = check('one hub', hub, hub.slice(1).map((n) => ['top', n.id]));
// No two pipes leave the hub at the same point.
const starts = new Set(hp.map((p) => p.pts[0].x + ',' + p.pts[0].y));
if (starts.size !== hp.length) fail('one hub: ' + hp.length + ' pipes leave from ' + starts.size + ' points');
// Links between equal ranks: tiles side by side on one row, linked as [smaller id, larger id].
check('equal ranks', [node('e1', 0, 12), node('e2', 168, 12), node('e3', 336, 12), node('e4', 504, 12)],
  [['e1', 'e2'], ['e1', 'e4'], ['e2', 'e3']]);
// The same, one row lower than the other: drawn down from the upper tile.
const fp = check('equal, apart', [node('f1', 0, 204), node('f2', 336, 12)], [['f1', 'f2']]);
if (fp[0] && fp[0].a !== 'f2') fail('equal, apart: led by ' + fp[0].a + ', not the upper tile f2');
// One tile linked with two tiles below it, all of one rank (no rank set yet), the ids sorting the
// lower tiles first as the server sends them: both lines run from the upper tile's bottom to each
// lower tile's top, the same way, and no longer than straight down and across.
const pn = [node('m9', 12, 12), node('a1', -156, 396), node('c3', 180, 396)];
const pp = check('equal, below', pn, [['a1', 'm9'], ['c3', 'm9']]);
const len = (p) => p.pts.slice(1).reduce((s, q, i) => s + Math.abs(q.x - p.pts[i].x) + Math.abs(q.y - p.pts[i].y), 0);
for (const p of pp) {
  const lo = pn.find((n) => n.id === p.b), first = p.pts[0], last = p.pts[p.pts.length - 1];
  if (p.a !== 'm9') fail('equal, below: ' + p.b + ' led by ' + p.a);
  else if (Math.abs(first.y - (12 + T)) > 1 || Math.abs(last.y - lo.y) > 1) fail('equal, below: ' + p.b + ' not bottom to top: ' + JSON.stringify(p.pts));
  const direct = Math.abs(last.x - first.x) + Math.abs(last.y - first.y);
  if (len(p) > direct + 1) fail('equal, below: ' + p.b + ' takes ' + len(p) + ' where ' + direct + ' would do');
}
if (pp.length === 2 && (pp[0].pts.length !== pp[1].pts.length || Math.abs(len(pp[0]) - len(pp[1])) > 2 * 24)) fail('equal, below: the two lines differ: ' + JSON.stringify(pp.map((p) => p.pts)));
// Lines follow positions, not ranks: the lower-ranked tile sits higher on the map, so the line
// runs from its bottom down to the higher-ranked tile's top, sent as [higher rank, lower rank].
const ip = check('rank inverted', [node('lo', 12, 12, 30), node('hi', 12, 396, 90)], [['hi', 'lo']]);
if (ip[0] && (ip[0].a !== 'lo' || ip[0].pts.length !== 2 || Math.abs(ip[0].pts[0].y - (12 + T)) > 1 || Math.abs(ip[0].pts[1].y - 396) > 1)) fail('rank inverted: not straight down from lo: ' + JSON.stringify(ip[0]));
// Two level tiles with nothing between them: one straight run, side to side.
const sp = check('level, side by side', [node('s1', 0, 12), node('s2', 168, 12)], [['s2', 's1']]);
if (sp[0] && (sp[0].pts.length !== 2 || Math.abs(sp[0].pts[0].y - sp[0].pts[1].y) > 0.5 || Math.abs(sp[0].pts[0].x - sp[0].pts[1].x) !== 48)) fail('level, side by side: not straight across: ' + JSON.stringify(sp[0].pts));
console.log(process.exitCode ? 'FAIL' : 'ok');
`

const trafficCheck = `
import { pipeRouter, trafficPipes } from './map.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120, TAG = 24;
const node = (id, x, y) => ({ id, x, y, rank: 50, stuck: false });
const through = (u, v, n) => Math.max(u.x, v.x) > n.x + 1 && Math.min(u.x, v.x) < n.x + T - 1 && Math.max(u.y, v.y) > n.y - TAG + 1 && Math.min(u.y, v.y) < n.y + T - 1;
// A lead linked with two agents below it; a fourth agent, not linked, further along.
const nodes = [node('top', 180, 12), node('r1', 12, 396), node('r2', 348, 396), node('far', 684, 396)];
const at = new Map(nodes.map((n) => [n.id, n]));
const lines = [['top', 'r1'], ['top', 'r2']];
const hier = pipeRouter.layPipes(lines, at);
const traffic = [
  { from: 'top', to: 'r1', kind: 'prompt', count1h: 1 },   // linked: along the link's line
  { from: 'r2', to: 'r1', kind: 'prompt', count1h: 2 },    // both linked with top, not with each other
  { from: 'far', to: 'r2', kind: 'prompt', count1h: 1 },   // not linked at all
  { from: 'unknown', to: 'r1', kind: 'prompt', count1h: 1 },
];
const out = trafficPipes({ nodes, lines, traffic }, at, hier);
const find = (a, b) => out.find((p) => p.a === a && p.b === b || p.a === b && p.b === a);
if (find('top', 'r1')) fail('a linked pair got a route of its own: ' + JSON.stringify(find('top', 'r1')));
for (const [a, b] of [['r2', 'r1'], ['far', 'r2']]) {
  const p = find(a, b);
  if (!p) { fail('no route ' + a + ' to ' + b); continue; }
  if (p.a !== a) fail(a + '-' + b + ': starts at ' + p.a + ', not the sender ' + a);
  if (p.ride) fail(a + '-' + b + ': a ride route');
  // Its own route, between the two tiles: it never reaches a third agent's tile.
  for (let i = 1; i < p.pts.length; i++) for (const n of nodes) {
    if (n.id !== p.a && n.id !== p.b && through(p.pts[i - 1], p.pts[i], n)) fail(a + '-' + b + ' runs through ' + n.id);
  }
  if (p.pts.some((q) => q.y < 396 - 1)) fail(a + '-' + b + ': climbs above the two tiles (by a third agent?): ' + JSON.stringify(p.pts));
}
if (!out.some((p) => p.unknown && p.b === 'r1')) fail('no "?" for the unknown sender');
console.log(process.exitCode ? 'FAIL' : 'ok');
`
