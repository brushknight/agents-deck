package web_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

// The map's lines (rules/mapRouter.js pipeRouter), run in node when it is installed:
// one pipe per link, from the upper tile into the lower one's, square runs
// only, none through another tile or its tag, and none closer than the grid's
// margin (12) to one. The cases the links make: an agent linked with several
// above it, one agent everyone links with (more ports than one side has),
// and links between tiles side by side and a row apart.
func TestMapLines(t *testing.T) { runJSCheck(t, linesCheck, "rules/mapRouter.js") }

// The lines on a whole fleet, as Tidy up lays out the demo deck: Boss on the
// left with six links, a project block of a lead and seven reports, two more
// projects. No line runs through a tile, a tag, or a project's block that
// neither of its agents is in, nor, from outside a block, in the gaps between
// its tiles; no two lines share a run or cross; every line ends at the middle
// of an edge, several on one edge as a bundle centred on it, 12 apart, but on
// a tile's top beside its tag; a lower tile takes a line at its bottom only
// when it has no free side; the lead's reports all leave its bottom; and no
// line climbs over its upper tile unless a project's block stands between the
// two. Then Boss with six links in the clear, as on the design: one bundle out
// of Boss's bottom, the left links on the left lanes, each line a drop, a run
// and a drop, the two sides' runs at the same depths.
func TestMapFleet(t *testing.T) { runJSCheck(t, fleetCheck, "rules/mapRouter.js") }

// runJSCheck runs check in node, beside the static files it imports, when
// node is installed.
func runJSCheck(t *testing.T, check string, static ...string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	files := map[string]string{"package.json": `{"type": "module"}`, "check.js": check}
	for _, name := range static {
		b, err := fs.ReadFile(web.Static(), name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(b)
	}
	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command(node, filepath.Join(dir, "check.js")).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

const linesCheck = `
import { pipeRouter } from './rules/mapRouter.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120, TAG = 24; // a tile, and its project tag over it (6 up, 18 high)
const node = (id, x, y) => ({ id, x, y });
// on: whether a point is on the edge of a tile.
const on = (p, n) => (Math.abs(p.y - n.y) < 1 || Math.abs(p.y - n.y - T) < 1) && p.x >= n.x - 1 && p.x <= n.x + T + 1
  || (Math.abs(p.x - n.x) < 1 || Math.abs(p.x - n.x - T) < 1) && p.y >= n.y - 1 && p.y <= n.y + T + 1;
// through: whether a straight run from u to v goes inside a tile (or its tag), or within m of it.
const through = (u, v, n, m = 0) => Math.max(u.x, v.x) > n.x - m + 1 && Math.min(u.x, v.x) < n.x + T + m - 1 && Math.max(u.y, v.y) > n.y - TAG - m + 1 && Math.min(u.y, v.y) < n.y + T + m - 1;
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
      if (through(p.pts[i - 1], p.pts[i], n, 12)) fail(name + ': ' + a + '-' + b + ' runs through or along ' + n.id);
    }
    for (let i = 1; i < p.pts.length; i++) { const u = p.pts[i - 1], v = p.pts[i]; if (Math.abs(u.x - v.x) > 0.5 && Math.abs(u.y - v.y) > 0.5) fail(name + ': ' + a + '-' + b + ' has a slanted run'); }
  }
  return pipes;
}
// A tile with several links above: three higher agents in a row, one lower agent under the middle.
check('several above', [node('h1', -156, 12), node('h2', 12, 12), node('h3', 180, 12), node('lo', 12, 228)],
  [['h1', 'lo'], ['h2', 'lo'], ['h3', 'lo']]);
// One agent everyone links to: 14 agents under one, in two rows, more than a side's 9 ports.
const hub = [node('top', 516, -204)];
for (let i = 0; i < 14; i++) hub.push(node('a' + i, (i % 7) * 168, 12 + Math.floor(i / 7) * 192));
const hp = check('one hub', hub, hub.slice(1).map((n) => ['top', n.id]));
// No two pipes leave the hub at the same point.
const starts = new Set(hp.map((p) => p.pts[0].x + ',' + p.pts[0].y));
if (starts.size !== hp.length) fail('one hub: ' + hp.length + ' pipes leave from ' + starts.size + ' points');
// Tiles side by side on one row, linked as [smaller id, larger id].
check('one row', [node('e1', 0, 12), node('e2', 168, 12), node('e3', 336, 12), node('e4', 504, 12)],
  [['e1', 'e2'], ['e1', 'e4'], ['e2', 'e3']]);
// One tile a row lower than the other: drawn down from the upper tile.
const fp = check('equal, apart', [node('f1', 0, 204), node('f2', 336, 12)], [['f1', 'f2']]);
if (fp[0] && fp[0].a !== 'f2') fail('equal, apart: led by ' + fp[0].a + ', not the upper tile f2');
// One tile linked with two tiles below it, the ids sorting the lower tiles first as the server
// sends them: both lines run from the upper tile's bottom to each lower tile's top, the same way,
// and no longer than straight down and across.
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
// Lines follow positions: sent as [lower tile, upper tile], the line still runs from the upper
// tile's bottom straight down to the lower one's top.
const ip = check('upper first', [node('up', 12, 12), node('dn', 12, 396)], [['dn', 'up']]);
if (ip[0] && (ip[0].a !== 'up' || ip[0].pts.length !== 2 || Math.abs(ip[0].pts[0].y - (12 + T)) > 1 || Math.abs(ip[0].pts[1].y - 396) > 1)) fail('upper first: not straight down from up: ' + JSON.stringify(ip[0]));
// Two level tiles with nothing between them: one straight run, side to side.
const sp = check('level, side by side', [node('s1', 0, 12), node('s2', 168, 12)], [['s2', 's1']]);
if (sp[0] && (sp[0].pts.length !== 2 || Math.abs(sp[0].pts[0].y - sp[0].pts[1].y) > 0.5 || Math.abs(sp[0].pts[0].x - sp[0].pts[1].x) !== 48)) fail('level, side by side: not straight across: ' + JSON.stringify(sp[0].pts));
console.log(process.exitCode ? 'FAIL' : 'ok');
`

const fleetCheck = `
import { pipeRouter, clustersOf } from './rules/mapRouter.js';
const fail = (m) => { console.error(m); process.exitCode = 1; };
const T = 120, TAG = 23, GAP = 12; // a tile, its project tag as drawn (from 23 above it), the grid
const lanes = (n) => Array.from({ length: n }, (_, i) => GAP * Math.floor(i - (n - 1) / 2 + 0.5));
const box = (n) => ({ x0: n.x, y0: n.y - TAG, x1: n.x + T, y1: n.y + T });
// tagHalf: half a project tag's width, as settings.css draws it (10px mono, 6px padding a side).
const tagHalf = (name) => (name ? Math.min(150, 6.4 * name.length + 12) / 2 : 0);
// gap: whether a point is in a gap between two tiles of a block: tiles of it on both sides.
const gap = (q, c, ns) => {
  const tb = ns.map(box).filter((b) => b.x0 > c.x0 && b.x1 < c.x1 && b.y0 > c.y0 && b.y1 < c.y1);
  if (tb.some((b) => q.x >= b.x0 - GAP && q.x <= b.x1 + GAP && q.y >= b.y0 - GAP && q.y <= b.y1 + GAP)) return false; // at a tile, not between
  const row = tb.filter((b) => q.y > b.y0 - GAP && q.y < b.y1 + GAP), col = tb.filter((b) => q.x > b.x0 - GAP && q.x < b.x1 + GAP);
  return row.some((b) => b.x1 + GAP <= q.x) && row.some((b) => b.x0 - GAP >= q.x) || col.some((b) => b.y1 + GAP <= q.y) && col.some((b) => b.y0 - GAP >= q.y);
};
// cuts: whether a straight run from u to v goes inside a box, grown by m.
const cuts = (u, v, b, m = 0) => Math.max(u.x, v.x) > b.x0 - m + 0.5 && Math.min(u.x, v.x) < b.x1 + m - 0.5 && Math.max(u.y, v.y) > b.y0 - m + 0.5 && Math.min(u.y, v.y) < b.y1 + m - 0.5;
// inside: whether a tile is one of a block's (a tile of another project can stand in its box).
const inside = (n, c) => c.ids.includes(n.id);
const centred = (n, c) => n.x + T / 2 > c.x0 && n.x + T / 2 < c.x1 && n.y + T / 2 > c.y0 && n.y + T / 2 < c.y1;
// edgeOf: the edge of tile n a point is on (0 bottom, 1 top, 2 right, 3 left) and how far from its middle.
function edgeOf(p, n) {
  if (Math.abs(p.y - n.y - T) < 0.5 && p.x > n.x && p.x < n.x + T) return [0, p.x - n.x - T / 2];
  if (Math.abs(p.y - n.y) < 0.5 && p.x > n.x && p.x < n.x + T) return [1, p.x - n.x - T / 2];
  if (Math.abs(p.x - n.x - T) < 0.5 && p.y > n.y && p.y < n.y + T) return [2, p.y - n.y - T / 2];
  if (Math.abs(p.x - n.x) < 0.5 && p.y > n.y && p.y < n.y + T) return [3, p.y - n.y - T / 2];
  return null;
}
// tagBox: a project tag as settings.css draws it: centred over its tile, as wide as its name.
const tagBox = (n, groups) => { const h = tagHalf(groups?.get(n.id)); return h ? { x0: n.x + T / 2 - h, y0: n.y - 23, x1: n.x + T / 2 + h, y1: n.y - 6 } : null; };
const len = (p) => p.pts.slice(1).reduce((s, q, i) => s + Math.abs(q.x - p.pts[i].x) + Math.abs(q.y - p.pts[i].y), 0);
// check lays the lines and checks them. opt.cross: the crossings allowed (0), opt.own: of those,
// between two lines of one tile (0); opt.lead: the lead's reports leave its bottom (fleet only).
function check(name, nodes, lines, groups, opt = {}) {
  const { cross = 0, own = 0, lead = false, bundles: centre = true, detour = Infinity, skip = 0, over = false, bottom = false } = opt;
  const at = new Map(nodes.map((n) => [n.id, n]));
  const pipes = pipeRouter.layPipes(lines, at, groups);
  const clusters = clustersOf(at, groups);
  if (pipes.length !== lines.length) fail(name + ': ' + pipes.length + ' pipes for ' + lines.length + ' links');
  const bundles = new Map();
  for (const p of pipes) {
    const a = at.get(p.a), b = at.get(p.b), id = p.a + '-' + p.b;
    const segs = p.pts.slice(1).map((v, i) => [p.pts[i], v]);
    for (const [u, v] of segs) {
      if (Math.abs(u.x - v.x) > 0.5 && Math.abs(u.y - v.y) > 0.5) fail(name + ': ' + id + ' has a slanted run');
      for (const n of nodes) if (n !== a && n !== b && cuts(u, v, box(n), GAP)) fail(name + ': ' + id + ' runs through or along ' + n.id);
      for (const n of nodes) { const t = tagBox(n, groups); if (t && cuts(u, v, t)) fail(name + ': ' + id + ' runs through the tag of ' + n.id); }
      for (const c of clusters) {
        if (inside(a, c) === inside(b, c) && !(!inside(a, c) && (centred(a, c) || centred(b, c)))) {
          // A block of neither: never between its tiles (by its edge only when nothing else will do).
          if (!inside(a, c) && cuts(u, v, c)) {
            const n = Math.round((Math.abs(v.x - u.x) + Math.abs(v.y - u.y)) / GAP);
            for (let k = 0; k <= n; k++) {
              const q = { x: u.x + ((v.x - u.x) * k) / (n || 1), y: u.y + ((v.y - u.y) * k) / (n || 1) };
              if (gap(q, c, nodes)) { fail(name + ': ' + id + ' runs through a project block, at ' + JSON.stringify(q)); break; }
            }
          }
          continue;
        }
        // From outside, or from a tile of another project standing in its box: never between its tiles.
        const n = Math.round((Math.abs(v.x - u.x) + Math.abs(v.y - u.y)) / GAP);
        for (let k = 0; k <= n; k++) {
          const q = { x: u.x + ((v.x - u.x) * k) / (n || 1), y: u.y + ((v.y - u.y) * k) / (n || 1) };
          if (gap(q, c, nodes)) { fail(name + ': ' + id + ' comes into its block between two of its tiles, at ' + JSON.stringify(q)); break; }
        }
      }
    }
    // Ends at the middle of an edge, or on a lane of a bundle there.
    for (const [n, q] of [[a, p.pts[0]], [b, p.pts[p.pts.length - 1]]]) {
      const e = edgeOf(q, n);
      if (!e) { fail(name + ': ' + id + ' ends off an edge of ' + n.id + ': ' + JSON.stringify(q)); continue; }
      const key = n.id + '/' + e[0];
      bundles.set(key, [...(bundles.get(key) || []), e[1]]);
      const h = tagHalf(groups?.get(n.id));
      if (e[0] === 1 && h && Math.abs(e[1]) < h + GAP / 2) fail(name + ': ' + id + ' comes through the tag of ' + n.id + ', ' + e[1] + ' from its middle');
      // Never under the status badge (settings.css .mk: 30 across, 16 out past the top right
      // corner): every tile can turn stuck.
      if (e[0] === 1 && e[1] > T / 2 - 14 || e[0] === 2 && e[1] < 14 - T / 2) fail(name + ': ' + id + ' ends under the badge of ' + n.id + ': ' + JSON.stringify(q));
    }
    // Corners as the map draws them (rules/mapPipes.js pipePath) (cut to half a run between two corners, to a whole end run):
    // each at the radius the router gave it, R0 at least, so no run is shorter than its corners.
    for (let i = 1; i < p.pts.length - 1; i++) {
      const run = (u, v) => Math.abs(u.x - v.x) + Math.abs(u.y - v.y), r = p.radii[i - 1];
      const drawn = Math.min(r, run(p.pts[i - 1], p.pts[i]) / (i > 1 ? 2 : 1), run(p.pts[i], p.pts[i + 1]) / (i < p.pts.length - 2 ? 2 : 1));
      if (r < GAP - 0.5 || drawn < r - 0.5) fail(name + ': ' + id + ' turns at ' + JSON.stringify(p.pts[i]) + ' with r' + r + ', drawn r' + drawn);
    }
    // From outside a block, a line comes in at an edge that faces out of it: nothing of the block
    // straight out from where it lands.
    for (const c of clusters) for (const [n, q, o] of [[a, p.pts[0], b], [b, p.pts[p.pts.length - 1], a]]) {
      const e = edgeOf(q, n);
      if (!e || !inside(n, c) || inside(o, c)) continue;
      const far = 1e5, r = [{ x: q.x, y: far }, { x: q.x, y: -far }, { x: far, y: q.y }, { x: -far, y: q.y }][e[0]];
      const hit = nodes.find((m) => m !== n && inside(m, c) && cuts(q, r, box(m), GAP / 2));
      if (hit) fail(name + ': ' + id + ' comes into ' + n.id + ' from inside its block, past ' + hit.id);
    }
    // A lower tile's bottom: only when it has no free side (no tile beside it, a row of 24 apart).
    const lastE = edgeOf(p.pts[p.pts.length - 1], b);
    const freeSide = [-1, 1].some((s) => !nodes.some((n) => n !== b && Math.abs(n.y - b.y) < T && (s < 0 ? n.x < b.x && n.x + T + 2 * GAP + 24 > b.x : n.x > b.x && n.x < b.x + T + 2 * GAP + 24)));
    if (!bottom && lastE && lastE[0] === 0 && b.y > a.y + T / 2 && freeSide) fail(name + ': ' + id + ' comes into the bottom of ' + p.b + ', which has a free side');
    if (lead && p.a === 'gl0001' && edgeOf(p.pts[0], a)?.[0] !== 0) fail(name + ': ' + id + ' does not leave the bottom of ' + p.a);
    // No loops: no line much longer than it is laid alone.
    const alone = len(pipeRouter.layPipes([[p.a, p.b]], at, groups)[0]);
    if (len(p) > alone + detour) fail(name + ': ' + id + ' takes ' + len(p) + ', more than ' + detour + ' over ' + alone + ' alone: ' + JSON.stringify(p.pts));
    if (len(p) > Math.max(1.5 * alone, alone + 2 * T)) fail(name + ': ' + id + ' takes ' + len(p) + ', alone ' + alone + ': ' + JSON.stringify(p.pts));
    // Over the top: above the upper tile's tag, with no project block between the two.
    const top = Math.min(a.y, b.y) - TAG - GAP;
    const span = { x0: Math.min(a.x, b.x), y0: Math.min(a.y, b.y), x1: Math.max(a.x, b.x) + T, y1: Math.max(a.y, b.y) + T };
    // (A line out of a block from a tile inside it leaves where the block lets it.)
    const blocked = clusters.some((c) => inside(a, c) !== inside(b, c) || !inside(a, c) && !inside(b, c) && c.x0 < span.x1 && c.x1 > span.x0 && c.y0 < span.y1 && c.y1 > span.y0);
    if (!over && !blocked && p.pts.some((q) => q.y < top - 0.5)) fail(name + ': ' + id + ' climbs over the top: ' + JSON.stringify(p.pts));
  }
  for (const [key, offs] of bundles) {
    const [nid, d] = key.split('/');
    if (d === '1' && tagHalf(groups?.get(nid)) || !centre) continue; // beside the tag, checked above
    // GAP apart, no lane skipped (it reads as a missing line; opt.skip: as many allowed, where
    // no slide lines up a line that would step a lane), and centred on the edge to two lanes: a
    // bundle slides off the badge, or so a line of it drops straight.
    const got = [...offs].sort((x, y) => x - y), mean = (l) => l.reduce((s, o) => s + o, 0) / l.length;
    if (got.some((o, i) => i && o - got[i - 1] < GAP - 0.5) || got[got.length - 1] - got[0] > GAP * (got.length - 1 + skip) + 0.5 || Math.abs(mean(got) - mean(lanes(got.length))) > 2 * GAP + 0.5) fail(name + ': the lines on ' + key + ' leave at ' + got + ' from its middle, not ' + lanes(got.length));
  }
  // No two lines share a run.
  const runs = pipes.flatMap((p) => p.pts.slice(1).map((v, i) => [p.a + '-' + p.b, p.pts[i], v, p]));
  let crossed = 0, ownCrossed = 0;
  const twice = new Map();
  for (let i = 0; i < runs.length; i++) for (let k = i + 1; k < runs.length; k++) {
    const [x, u1, v1, p1] = runs[i], [y, u2, v2, p2] = runs[k];
    if (x === y) continue;
    const level = (u, v) => Math.abs(u.y - v.y) < 0.5;
    let over = 0;
    if (level(u1, v1) && level(u2, v2) && Math.abs(u1.y - u2.y) < 0.5) over = Math.min(Math.max(u1.x, v1.x), Math.max(u2.x, v2.x)) - Math.max(Math.min(u1.x, v1.x), Math.min(u2.x, v2.x));
    if (!level(u1, v1) && !level(u2, v2) && Math.abs(u1.x - u2.x) < 0.5) over = Math.min(Math.max(u1.y, v1.y), Math.max(u2.y, v2.y)) - Math.max(Math.min(u1.y, v1.y), Math.min(u2.y, v2.y));
    if (over > 0.5) fail(name + ': ' + x + ' and ' + y + ' share a run of ' + over);
    // Or cross: a level run through an upright one, past both their ends.
    if (level(u1, v1) !== level(u2, v2)) {
      const [h1, h2, w1, w2] = level(u1, v1) ? [u1, v1, u2, v2] : [u2, v2, u1, v1];
      if (w1.x > Math.min(h1.x, h2.x) + 0.5 && w1.x < Math.max(h1.x, h2.x) - 0.5 && h1.y > Math.min(w1.y, w2.y) + 0.5 && h1.y < Math.max(w1.y, w2.y) - 0.5) {
        crossed++;
        if ([p1.a, p1.b].some((t) => t === p2.a || t === p2.b)) ownCrossed++;
        const pair = [x, y].sort().join(' and ');
        twice.set(pair, (twice.get(pair) || 0) + 1);
      }
    }
  }
  if (crossed > cross) fail(name + ': ' + crossed + ' crossings, more than ' + cross);
  // Two lines cross once at most: a second crossing undoes the first (a braid).
  for (const [pair, n] of twice) if (n > 1) fail(name + ': ' + pair + ' cross ' + n + ' times');
  if (ownCrossed > own) fail(name + ': ' + ownCrossed + ' crossings between lines of one tile, more than ' + own);
  return { at, pipes };
}
const node = (id, x, y) => ({ id, x, y });
// The demo deck after Tidy up: Boss (no project), Garden app (a lead over four, three
// more under them), Recipe book, Weather station.
const fleet = [
  node('bs0009', -564, 12), node('gl0001', -132, 12),
  node('ga0002', -348, 204), node('gd0003', -204, 204), node('ge0004', -60, 204), node('gm0005', 84, 204),
  node('gs0006', -276, 396), node('gq0007', -132, 396), node('gp0008', 12, 396),
  node('rb0013', 372, 12), node('rs0014', 372, 204),
  node('wl0010', -60, 684), node('wf0011', -132, 876), node('wc0012', 12, 876),
];
const project = { g: 'Garden app', r: 'Recipe book', w: 'Weather station' };
const groups = new Map(fleet.map((n) => [n.id, project[n.id[0]] || '']));
const links = [['bs0009', 'gl0001'], ['bs0009', 'gp0008'], ['bs0009', 'gq0007'], ['bs0009', 'rb0013'], ['bs0009', 'wc0012'], ['bs0009', 'wl0010'],
  ['gl0001', 'ga0002'], ['gl0001', 'gd0003'], ['gl0001', 'ge0004'], ['gl0001', 'gm0005'], ['gl0001', 'gs0006'],
  ['rb0013', 'rs0014'], ['wl0010', 'wc0012'], ['wl0010', 'wf0011']];
check('fleet', fleet, links, groups, { lead: true });
// The same, dragged a column right: no layout of the fleet is special.
check('fleet, moved', fleet.map((n) => node(n.id, n.x + 24, n.y)), links, groups, { lead: true });
// One tile dragged where the lines used to go wrong: into a block's gaps, round it and back,
// across their own bundle. Where two lines cross, it is because the tiles leave no other way.
const dragged = (id, x, y) => fleet.map((n) => (n.id === id ? node(id, x, y) : n));
check('Boss a row up, over the block', dragged('bs0009', -372, -84), links, groups);
check('Boss a row up', dragged('bs0009', -564, -180), links, groups, { skip: 1 });
// Boss 24 from the lead, its right side a single lane against the lead's tile: a bundle there
// can't keep to the middle.
check('Boss against the lead', dragged('bs0009', -276, -84), links, groups, { cross: 1, own: 1, bundles: false });
check('perf spike moved out', dragged('gp0008', 204, 540), links, groups);
// Boss two steps down, level with the lead: a Z across to the lead's side, not over its tag.
{
  const { pipes } = check('Boss two steps down', dragged('bs0009', -564, 60), links, groups);
  const p = pipes.find((q) => q.a === 'bs0009' && q.b === 'gl0001' || q.b === 'bs0009' && q.a === 'gl0001');
  if (p.pts.some((q) => q.y < 12 - TAG - GAP)) fail('Boss two steps down: Boss to the lead goes over the top: ' + JSON.stringify(p.pts));
}
// The lead dragged right of its reports: Garden engineer's lane right of its tag is the badge's,
// so the line takes another edge, not a hook round the tile into the left lane.
// And Garden SRE's line off the lead's bottom left, not down past Garden engineer and back.
{
  const { pipes } = check('lead right of its reports', dragged('gl0001', 60, 12), links, groups, { detour: 2 * T });
  const p = pipes.find((q) => q.b === 'gs0006' || q.a === 'gs0006');
  if (len(p) > 636) fail('lead right of its reports: Garden SRE to the lead takes ' + len(p) + ', not 636: ' + JSON.stringify(p.pts));
}
// A Weather tile's tag up against the Garden block: Garden QA's bottom stays free for Boss.
check('Weather charts under Garden QA', dragged('wc0012', 156, 540), links, groups, { skip: 1 });
// The lead out of its block: its reports' lines come out of the block where it lets them, and
// Boss's lines to the block and below cross them.
check('lead out of its block', dragged('gl0001', -612, 348), links, groups, { cross: 5 });
// The lead's fan doesn't hang on tiles away from its block: Weather charts a step right, the
// lead's lines are as they are at rest, point for point.
{
  const lead = (ps) => ps.filter((p) => p.a === 'gl0001' && p.b !== 'bs0009').map((p) => p.b + ' ' + JSON.stringify(p.pts)).sort().join('\n');
  const rest = lead(pipeRouter.layPipes(links, new Map(fleet.map((n) => [n.id, n])), groups));
  const { pipes } = check('Weather charts a step right', dragged('wc0012', 60, 876), links, groups);
  if (lead(pipes) !== rest) fail('Weather charts a step right: the lead\'s lines are not as at rest:\n' + lead(pipes) + '\nat rest:\n' + rest);
}
// The lead left of its block, level with Garden architect: a straight line across, no step (its
// other lines come down into their tiles' tops, over the architect).
{
  const { pipes } = check('lead left of its block', dragged('gl0001', -564, 204), links, groups, { over: true });
  const p = pipes.find((q) => q.b === 'ga0002' || q.a === 'ga0002');
  if (p.pts.length !== 2) fail('lead left of its block: Garden architect to the lead is not straight across: ' + JSON.stringify(p.pts));
}
// The lead below and left of its block: its lines cross Boss's on their way up, no more than
// where they must.
check('lead below its block', dragged('gl0001', -612, 492), links, groups, { cross: 10 });
// The lead under its block's right side: its lines don't braid.
check('lead under its block', dragged('gl0001', 156, 492), links, groups, { cross: 3 });
// A line drawn from Weather firmware to Recipe search: round the long way, up into Weather
// firmware's bottom, rather than across Boss's lines.
check('Weather firmware to Recipe search', dragged('rs0014', 468, 252), [...links, ['wf0011', 'rs0014']], groups, { bottom: true });
// A project name wider than its tile: no line runs through the tag's overhang.
check('a long project name', fleet, links, new Map(fleet.map((n) => [n.id, n.id[0] === 'r' ? 'Recipe book and kitchen planner app' : project[n.id[0]] || ''])));
// Boss with six links in the clear, three each side, a row lower.
const band = [node('boss', 516, -204), ...[-720, -480, -240, 240, 480, 720].map((o, k) => node('l' + k, 516 + o, 12))];
const { at, pipes } = check('band', band, band.slice(1).map((n) => ['boss', n.id]), new Map(), { cross: Infinity, own: Infinity });
const bx = 516 + T / 2, depth = new Map();
for (const p of pipes) {
  const first = p.pts[0], lo = at.get(p.b), e = edgeOf(first, at.get('boss'));
  if (p.a !== 'boss' || !e || e[0] !== 0) { fail('band: ' + p.b + ' does not leave the bottom of boss: ' + JSON.stringify(p.pts)); continue; }
  if ((lo.x + T / 2 < bx) !== (first.x < bx + GAP / 2)) fail('band: ' + p.b + ' leaves on the wrong side: ' + first.x);
  if (p.pts.length !== 4) fail('band: ' + p.b + ' is not a drop, a run and a drop: ' + JSON.stringify(p.pts));
  if (p.pts.some((q) => q.y < -204 + T - 0.5)) fail('band: ' + p.b + ' climbs above boss');
  depth.set(p.b, p.pts[1].y);
}
for (const [l, r] of [['l0', 'l5'], ['l1', 'l4'], ['l2', 'l3']]) if (depth.get(l) !== depth.get(r)) fail('band: ' + l + ' runs at ' + depth.get(l) + ', ' + r + ' at ' + depth.get(r));
console.log(process.exitCode ? 'FAIL' : 'ok');
`
