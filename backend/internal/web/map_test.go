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
// one pipe per link, from the higher agent's tile into the lower one's,
// square runs only, and none through another tile or its tag. The cases the
// links make: an agent linked with several above it, one agent everyone
// links with (more than a bundle's 11 lanes), and links between agents of
// the same rank, side by side and a row apart.
func TestMapLines(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	b, err := fs.ReadFile(web.Static(), "map.js")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"map.js": string(b), "package.json": `{"type": "module"}`, "check.js": linesCheck}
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
const node = (id, x, y) => ({ id, x, y, rank: 50, stuck: false });
// on: whether a point is on the edge of a tile.
const on = (p, n) => (Math.abs(p.y - n.y) < 1 || Math.abs(p.y - n.y - T) < 1) && p.x >= n.x - 1 && p.x <= n.x + T + 1
  || (Math.abs(p.x - n.x) < 1 || Math.abs(p.x - n.x - T) < 1) && p.y >= n.y - 1 && p.y <= n.y + T + 1;
// through: whether a straight run from u to v goes inside a tile (or its tag).
const through = (u, v, n) => Math.max(u.x, v.x) > n.x + 1 && Math.min(u.x, v.x) < n.x + T - 1 && Math.max(u.y, v.y) > n.y - TAG + 1 && Math.min(u.y, v.y) < n.y + T - 1;
function check(name, nodes, lines) {
  const at = new Map(nodes.map((n) => [n.id, n]));
  const pipes = pipeRouter.layPipes(lines, at);
  if (pipes.length !== lines.length) fail(name + ': ' + pipes.length + ' pipes for ' + lines.length + ' links');
  for (const [a, b] of lines) {
    const p = pipes.find((q) => q.a === a && q.b === b);
    if (!p) { fail(name + ': no pipe ' + a + ' to ' + b); continue; }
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
// The same, one row lower than the other: a link drawn up a row.
check('equal, apart', [node('f1', 0, 204), node('f2', 336, 12)], [['f1', 'f2']]);
console.log(process.exitCode ? 'FAIL' : 'ok');
`
