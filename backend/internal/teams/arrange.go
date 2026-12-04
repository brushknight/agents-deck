package teams

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// Arranging: where nodes go when nobody has moved them. It is a layered
// tree, laid out so that lines of different parents don't cross.
//
// Agents bunch by deck project: each project a compact bunch in a frame,
// and the agents with no project a block of their own. The top agent (the
// team file's root) sits on top, centred over the whole map. Under it, one
// band:
//
//   - Team bunches (a project where someone has reports) stand at the two
//     ends, left and right, the bunches whose lead reports to the top agent
//     first. Their leads are in the band's first row with nothing above
//     them, so the top agent's pipes to the leads run out above the band
//     and never cross each other or pass over a tile.
//   - When one row of teams makes the map too wide for the screen, each end
//     takes a second tier, bricked: a second-tier team's lead sits right
//     under a gap after a first-tier team (between two of them, or between
//     the end and the middle), so the top agent's pipe drops straight down
//     that gap to it, clear of every block. Only a team with one lead and
//     no orphans goes down; the gap at the map's outer edge is never used
//     (the map draws a pipe down such a gap close to the tiles, where it
//     would have to jog across a team's own pipes).
//   - Between the ends, under the top agent, the agents that report to it
//     with no team. First, in one row right under it, those the team file
//     names as its reports (not by default) that lead no one, and the
//     bunches of projects with no lead that hold one (those first in the
//     bunch): its pipes to them are short, and no default report sits above
//     one. Then the block of agents with no project, right under that row
//     (or with the other bunches beside it), so its bus stays short; then
//     the other bunches of projects with no lead, in the deck's order. The
//     top agent sits over this middle, so its pipes into it stay between
//     the team bunches. When the two ends differ in width by more than the
//     middle, the narrow end gets room so the top agent still sits over
//     the middle.
//   - Only when that fits the screen far better do the last team bunches
//     go into the middle, under the other bunches.
//
// Inside a team bunch a lead sits centred over its reports. A report with
// reports of its own (a sub-lead) stands over its own subtree; the other
// reports make a block in the middle, under the lead, and the sub-leads'
// subtrees go on either side, as even as they go. So a parent's children
// are one contiguous run in each row, ordered by x, and no subtree sits
// inside another. The reports' block follows design board MAP-14 (compact
// groups, build10.py compact2()): two columns, one on each side of a centre
// channel the lead sits over, rows 84 apart (the lead to its first row
// too), each row filled inner left, then inner right. The pipes to the
// lower rows run down the channel: it is 70 wide, or 9 a pipe and 20 on
// each side. More than 8 reports take four columns, 46 apart on each side.
// Agents of the project whose parent is outside it (the top agent, say:
// MAP-14's orphans) sit 70 to the right of the block, level with its first
// row; such teams go on the left, so the top agent's pipes to them don't
// pass over the team. A lead's reports with no project join its bunch;
// reports from another project stay in that project's bunch (their pipes
// may cross).
//
// The other blocks are about square: ceil(sqrt(n)) columns, a little wider
// for the bunches in the middle, and never wider than their agents need. Of
// those choices, of the tiers and of the ways the middle wraps into rows,
// the arrangement takes the one shown largest on a 1920x1080 screen, as a
// wall and as a desk with the sidebar (the smaller of the two). Bunches
// stay bunchGap apart and rows rowGap apart. Spots and frames moved by hand
// stay where they are.

// arrangeVersion is the arrangement Place follows. A view arranged by an
// older one is arranged again, once, keeping what was moved by hand.
const arrangeVersion = 10

// migrate brings a view from an older arrangement to this one. It
// reports whether the view needed it (and is then arranged again).
//
//   - Before the tree (arrangements 0 to 2) a spot meant a place in a grid
//     of groups: nothing of it fits the tree, so every spot and frame goes,
//     dragged ones too (those layouts never marked them). Only a spot this
//     build marked as moved by hand stays.
//   - Arrangement 3 (the first tree) kept those old drags as moved by hand:
//     a spot moved by hand before its tree was arranged goes too.
//   - Arrangement 4 could save a zoom made for a canvas that wasn't laid
//     out yet, or for the wall: only the view goes.
//   - From arrangement 5 (the tree) to 6 (bunches) the tiles move a lot:
//     the view goes so the map opens fitted.
//   - Arrangement 7 puts rows 190 apart (MAP-01's 70 between a lead and
//     its reports), so the lines bundle as on the board.
//   - Arrangement 8 is the layered tree: team bunches at the ends in
//     MAP-14's compact blocks, the top agent's other reports in the
//     middle. Nearly every tile moves, so all of it is arranged again and
//     the map opens fitted.
//   - Arrangement 9 stacks team blocks in two tiers when one row of teams
//     is too wide, and brings the block of agents with no project up under
//     the top agent's named reports.
//   - Arrangement 10 lays team blocks out as MAP-14 (two columns round a
//     centre channel, a lone last report centred under it).
//
// Either way the saved zoom and centre go, so the map opens fitted to the
// new arrangement.
func (l *Layout) migrate() bool {
	if l.Arranged >= arrangeVersion {
		return false
	}
	if l.Arranged < 3 {
		l.dropAuto() // the old layouts never marked drags: all of it goes
	} else if l.Arranged == 3 {
		var tree time.Time // when the tree was arranged: its automatic spots' earliest time
		for _, s := range l.Nodes {
			if !s.Hand && (tree.IsZero() || s.At.Before(tree)) {
				tree = s.At
			}
		}
		for id, s := range l.Nodes {
			if s.Hand && s.At.Before(tree) {
				delete(l.Nodes, id)
			}
		}
	}
	l.Zoom, l.Center = 1, Point{}
	l.Arranged = arrangeVersion
	return true
}

// dropAuto forgets every spot and frame nobody moved by hand, for arrange
// to place again.
func (l *Layout) dropAuto() {
	for id, s := range l.Nodes {
		if !s.Hand {
			delete(l.Nodes, id)
		}
	}
	for k, f := range l.Groups {
		if !f.Hand {
			delete(l.Groups, k)
		}
	}
}

// tile is a node's size on the map, and tagRoom the project tag's above it.
const (
	tile    = 120.0
	tagRoom = 26.0
)

// Spacing, in map units.
const (
	bunchGap = 90.0         // between bunches, on top of a cell's own gap
	rowGap   = 90.0         // between rows of bunches
	subGap   = CellW - tile // between two subtrees of one bunch, on top of a cell's own gap
	// lowerCost is how much smaller a fit counts when a team bunch goes into
	// the middle, where the top agent's pipe to its lead passes over tiles.
	lowerCost = 0.85
	maxTier2  = 3 // the most team bunches each end puts in its second tier
)

// A team's block, as on design board MAP-14 (compact groups, build10.py
// compact2()): gaps between tiles, and the channel down its middle.
const (
	teamColGap = 46.0 // between two columns on one side of the channel
	teamRowGap = 84.0 // between rows, and between the lead and its first row
	channelMin = 70.0 // the centre channel's width at least
	channelPad = 20.0 // and its room beside the trunk's pipes
	pipeGap    = 9.0  // between two pipes
	orphanGap  = 70.0 // from a block's right edge to the agents beside it
	margin     = (CellW - tile) / 2
	wideAfter  = 8 // a lead with more reports than this gets four columns, not two
)

// The screens the map is fitted to, less the margin the map leaves around
// a fit (80 on each side): a 1920x1080 wall, and the same screen as a desk,
// less the sidebar (208) and the top bar (44).
const (
	screenW = 1920.0 - 160
	screenH = 1080.0 - 160
	deskW   = 1920.0 - 208 - 160
	deskH   = 1080.0 - 44 - 160
)

// fitOf is how large a map w by h shows: the smaller of its fits on the
// desk and on the wall.
func fitOf(w, h float64) float64 {
	w = math.Max(w, CellW)
	return math.Min(math.Min(screenW/w, screenH/h), math.Min(deskW/w, deskH/h))
}

// cell is where one agent's tile sits: its top-left corner.
type cell struct {
	id   string
	x, y float64
}

// block is a laid-out piece of the map: its size and its agents' tiles,
// relative to its top-left corner. It holds a margin of half a cell's gap
// on the left and right, and a cell's gap under its last row.
type block struct {
	w, h  float64
	cells []cell
}

// add puts o into b with o's top-left corner at (x, y).
func (b *block) add(o block, x, y float64) {
	for _, c := range o.cells {
		b.cells = append(b.cells, cell{c.id, c.x + x, c.y + y})
	}
}

// row puts the pieces side by side, gap apart, top-aligned.
func row(pieces []block, gap float64) block {
	var b block
	for i, p := range pieces {
		if i > 0 {
			b.w += gap
		}
		b.add(p, b.w, 0)
		b.w += p.w
		b.h = math.Max(b.h, p.h)
	}
	return b
}

// rowsOf is cols, and the rows n agents take at most cols wide, with no
// empty column.
func rowsOf(n, cols int) (int, int) {
	cols = max(1, min(cols, n))
	rows := (n + cols - 1) / cols
	return (n + rows - 1) / rows, rows
}

// grid lays ids out in cells, rows at most cols wide, each row centred.
func grid(ids []string, cols int) block {
	n := len(ids)
	if n == 0 {
		return block{}
	}
	cols, rows := rowsOf(n, cols)
	b := block{w: float64(cols) * CellW, h: float64(rows) * CellH}
	for i, id := range ids {
		r := i / cols
		inRow := min(cols, n-r*cols)
		b.cells = append(b.cells, cell{id, (b.w-float64(inRow)*CellW)/2 + float64(i%cols)*CellW + margin, float64(r) * CellH})
	}
	return b
}

// compact lays a lead's reports out as on MAP-14 (build10.py compact2()):
// cols columns (2, or 4 for many), half on each side of a centre channel,
// teamColGap between two columns on one side and teamRowGap between rows.
// Each row fills from the channel out: inner left, inner right, then outer
// left, outer right; a lone report in the last row sits centred under the
// channel, where the trunk ends (as the Warden block shows). The pipes to
// the rows under the first run down the
// channel (the trunk), so it is channelMin wide, or pipeGap a pipe and
// channelPad on each side. It returns the block and the channel's centre,
// which its lead sits over.
func compact(ids []string, cols int) (block, float64) {
	n := len(ids)
	if n == 0 {
		return block{}, 0
	}
	half := cols / 2
	rows := (n + cols - 1) / cols
	cc := math.Max(channelMin, float64(max(0, n-cols))*pipeGap+2*channelPad)
	side := float64(half)*tile + float64(half-1)*teamColGap
	b := block{w: margin + 2*side + cc + margin, h: float64(rows-1)*(tile+teamRowGap) + CellH}
	for i, id := range ids {
		r, k := i/cols, i%cols
		// d: how far out from the channel; even k on the left, odd on the right.
		d := k / 2
		x := margin + side + cc + float64(d)*(tile+teamColGap)
		if k%2 == 0 {
			x = margin + float64(half-1-d)*(tile+teamColGap)
		}
		if k == 0 && i == n-1 {
			x = margin + side + cc/2 - tile/2 // alone in its row: centred
		}
		b.cells = append(b.cells, cell{id, x, float64(r) * (tile + teamRowGap)})
	}
	return b, margin + side + cc/2
}

// square is the columns of a block of n about square: ceil(sqrt(n*wide)).
func square(n int, wide float64) int {
	return max(1, int(math.Ceil(math.Sqrt(float64(n)*wide)-1e-9)))
}

// shape is one choice of block widths.
type shape struct {
	wide float64 // the middle's bunches: this much wider than square
}

// shapes are the choices, the squarest first: on a tie, the first wins.
var shapes = []shape{{1}, {1.5}, {2}, {0.6}}

// forest is a bunch's agents as trees: its roots (agents whose parent is
// outside the bunch) and each agent's children in the bunch, in the deck's
// order.
type forest struct {
	roots []string
	kids  map[string][]string
	lead  bool // a root reports to the top agent and has reports
	loose int  // roots with no reports: they sit to the right of the trees
}

// tree lays out id's subtree: id centred over its children; the children
// with no reports in a compact block in the middle, the sub-leads'
// subtrees on either side.
func (f *forest) tree(id string, s shape) block {
	kids := f.kids[id]
	if len(kids) == 0 {
		return block{w: CellW, h: CellH, cells: []cell{{id, margin, 0}}}
	}
	var leaves []string
	var left, right []block
	lw, rw := 0.0, 0.0
	for _, k := range kids {
		if len(f.kids[k]) == 0 {
			leaves = append(leaves, k)
		} else if t := f.tree(k, s); lw <= rw {
			left, lw = append(left, t), lw+t.w
		} else {
			right, rw = append(right, t), rw+t.w
		}
	}
	pieces := left
	channel := math.NaN()
	if len(leaves) > 0 {
		cols := 2
		if len(leaves) > wideAfter {
			cols = 4
		}
		b, c := compact(leaves, cols)
		pieces = append(pieces, b)
		channel = c
	}
	under := row(append(pieces, right...), subGap)
	// id goes over its reports' channel (MAP-14); with sub-leads, over the
	// middle of its children's tiles in the first row.
	x0, x1 := math.Inf(1), math.Inf(-1)
	for _, c := range under.cells {
		if c.y == 0 && slices.Contains(kids, c.id) {
			x0, x1 = math.Min(x0, c.x), math.Max(x1, c.x+tile)
		}
	}
	lx := (x0+x1)/2 - tile/2 // id's tile, from under's left
	if len(left) == 0 && len(right) == 0 && !math.IsNaN(channel) {
		lx = channel - tile/2
	}
	shift := math.Max(0, margin-lx)
	b := block{w: math.Max(under.w+shift, shift+lx+tile+margin), h: tile + teamRowGap + under.h}
	b.cells = append(b.cells, cell{id, shift + lx, 0})
	b.add(under, shift, tile+teamRowGap)
	return b
}

// block lays out the whole bunch: its trees side by side, and the roots
// with no reports (orphans, on MAP-14) in a row to their right, level with
// the trees' first row of reports. With no trees, the roots make a block
// wide times wider than square.
func (f *forest) block(s shape, wide float64) block {
	var trees []block
	var loose []string
	for _, r := range f.roots {
		if len(f.kids[r]) > 0 {
			trees = append(trees, f.tree(r, s))
		} else {
			loose = append(loose, r)
		}
	}
	if len(trees) == 0 {
		return grid(loose, square(len(loose), wide))
	}
	b := row(trees, subGap)
	x := b.w - margin + orphanGap
	for _, id := range loose {
		b.cells = append(b.cells, cell{id, x, tile + teamRowGap})
		x += tile + teamColGap
		b.w = x - teamColGap + margin
		b.h = math.Max(b.h, tile+teamRowGap+CellH)
	}
	return b
}

// leadsJoin gives a lead with no project its reports' project, when they
// all share one (a team's manager often runs outside the project's folders),
// so it heads its team's bunch rather than sitting with the agents of no
// project. Only the layout sees it: the agent's own project doesn't change.
func leadsJoin(project map[string]string, kids map[string][]string, parent map[string]string) map[string]string {
	out := maps.Clone(project)
	for lead, ks := range kids {
		if project[lead] != "" || parent[lead] == "" { // the top agent stays above every bunch
			continue
		}
		k, one := "", true
		for _, c := range ks {
			if p := project[c]; p == "" || k != "" && !strings.EqualFold(p, k) {
				one = false
				break
			} else {
				k = p
			}
		}
		if one && k != "" {
			out[lead] = k
		}
	}
	return out
}

// arrange places every node and group of m that nobody moved by hand.
func arrange(l *Layout, m *Map, project map[string]string, now time.Time) {
	kids := map[string][]string{}
	parent := map[string]string{}
	defaults := map[string]bool{} // the agents whose parent is the root by default
	in := map[string]bool{}
	for _, n := range m.Nodes {
		in[n.ID] = true
	}
	for _, n := range m.Nodes {
		defaults[n.ID] = n.DefaultParent
		if n.Parent != "" && in[n.Parent] && n.Parent != n.ID {
			kids[n.Parent] = append(kids[n.Parent], n.ID)
			parent[n.ID] = n.Parent
		}
	}
	project = leadsJoin(project, kids, parent)
	// The top agent: a lead with no parent, the one with the most reports.
	root := ""
	for _, n := range m.Nodes {
		if n.Parent == "" && n.Role == RoleLead && (root == "" || len(kids[n.ID]) > len(kids[root])) {
			root = n.ID
		}
	}
	proj := func(id string) string { return strings.ToLower(project[id]) }
	// The agents by project (lower case; "" = no project), in the deck's order.
	byKey := map[string][]string{}
	var keys []string
	for _, n := range m.Nodes {
		if n.ID == root {
			continue
		}
		k := proj(n.ID)
		if _, ok := byKey[k]; !ok && k != "" {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], n.ID)
	}
	keys = append(keys, "") // the agents with no project last: the projects' teams take theirs first
	claimed := map[string]bool{root: true}
	// claim walks id's children into f: those of project k, and those with no project.
	var claim func(f *forest, id, k string)
	claim = func(f *forest, id, k string) {
		for _, c := range kids[id] {
			if claimed[c] || proj(c) != k && proj(c) != "" {
				continue
			}
			claimed[c] = true
			f.kids[id] = append(f.kids[id], c)
			claim(f, c, k)
		}
	}
	var teams, middle []*forest // middle: the projects with no team
	var noProj *forest          // the agents with no project and no reports
	for _, k := range keys {
		set := map[string]bool{}
		for _, id := range byKey[k] {
			set[id] = !claimed[id]
		}
		f := &forest{kids: map[string][]string{}}
		// Its roots: first the agents whose parent is outside the project (and
		// can't take them in), then any left over (their parent went elsewhere).
		for pass := range 2 {
			for _, id := range byKey[k] {
				p := parent[id]
				if claimed[id] || pass == 0 && (set[p] || p != root && in[p] && proj(p) == "") {
					continue
				}
				claimed[id] = true
				f.roots = append(f.roots, id)
				claim(f, id, k)
			}
		}
		if len(f.roots) == 0 {
			continue
		}
		var trees, loose []string
		for _, r := range f.roots {
			if len(f.kids[r]) > 0 {
				trees = append(trees, r)
				f.lead = f.lead || parent[r] == root && root != ""
			} else {
				loose = append(loose, r)
			}
		}
		f.loose = len(loose)
		switch {
		case len(trees) == 0 && k == "":
			noProj = f
		case len(trees) == 0:
			middle = append(middle, f)
		case k == "":
			// No project, no frame: its trees stand with the teams, the rest
			// is the middle's block.
			teams = append(teams, &forest{roots: trees, kids: f.kids, lead: f.lead})
			if len(loose) > 0 {
				noProj = &forest{roots: loose, kids: f.kids}
			}
		default:
			teams = append(teams, f)
		}
	}
	// The top agent's own reports (named in the team file, not by default)
	// that lead no one go in the middle's first row, right under it: its
	// pipes to them stay short, and none runs past the default reports to
	// reach them. A project's bunch with one goes there too, those first.
	named := func(id string) bool { return root != "" && parent[id] == root && !defaults[id] }
	var firstIDs []string
	var firsts, rest []*forest
	if noProj != nil {
		var others []string
		for _, r := range noProj.roots {
			if named(r) {
				firstIDs = append(firstIDs, r)
			} else {
				others = append(others, r)
			}
		}
		noProj.roots = others
		if len(others) == 0 {
			noProj = nil
		}
	}
	for _, f := range middle {
		var mine, others []string
		for _, r := range f.roots {
			if named(r) {
				mine = append(mine, r)
			} else {
				others = append(others, r)
			}
		}
		if len(mine) > 0 {
			f.roots = append(mine, others...)
			firsts = append(firsts, f)
		} else {
			rest = append(rest, f)
		}
	}
	middle = rest
	// The teams whose lead reports to the top agent first.
	var ordered []*forest
	for _, lead := range []bool{true, false} {
		for _, f := range teams {
			if f.lead == lead {
				ordered = append(ordered, f)
			}
		}
	}
	teams = ordered

	y0 := 0.0 // the band's top
	if root != "" {
		y0 = CellH + rowGap/2
	}
	var best block
	bestX, bestScore := 0.0, -1.0
	for _, s := range shapes {
		tb := make([]block, len(teams))
		ends := make([]end, len(teams))
		for i, f := range teams {
			tb[i] = f.block(s, s.wide)
			ends[i] = end{b: tb[i], orphans: f.loose > 0, deep: len(f.roots) == 1 && f.loose == 0, lc: tb[i].cells[0].x + tile/2}
		}
		mb := make([]block, len(middle))
		for i, f := range middle {
			mb[i] = f.block(s, s.wide)
		}
		var first []block // the middle's first row
		if len(firstIDs) > 0 {
			// One row for a few; many wrap into a wide block (all of them
			// named, so still none under a default report).
			first = append(first, grid(firstIDs, square(len(firstIDs), 4*s.wide)))
		}
		for _, f := range firsts {
			first = append(first, f.block(s, s.wide))
		}
		var free *block
		if noProj != nil {
			b := noProj.block(s, s.wide)
			free = &b
		}
		for n := len(tb); n >= 0; n-- {
			for _, beside := range []bool{false, true} {
				if beside && (free == nil || len(mb) == 0) {
					continue
				}
				// The widths the middle's rows can wrap at: its bunches' total over 1, 2, ... rows.
				total, count := 0.0, len(mb)+len(tb)-n
				for _, b := range mb {
					total += b.w + bunchGap
				}
				for _, b := range tb[n:] {
					total += b.w + bunchGap
				}
				if free != nil && !beside {
					total, count = total+free.w+bunchGap, count+1
				}
				for k := 1; k <= max(1, count); k++ {
					for n2 := 0; n2 <= maxTier2; n2++ {
						b, x := band(ends[:n], tb[n:], first, mb, free, total/float64(k), n2, beside, root != "")
						score := fitOf(b.w, y0+b.h)
						if n < len(tb) {
							score *= lowerCost
						}
						if score > bestScore*1.02 {
							best, bestX, bestScore = b, x, score
						}
					}
				}
			}
		}
	}
	if root != "" {
		l.spot(root, Point{bestX - tile/2, 0}, now)
	}
	for _, c := range best.cells {
		l.spot(c.id, Point{c.x, y0 + c.y}, now)
	}
	frames(l, m, project, nil, now)
}

// spot places id at p, unless it was moved by hand.
func (l *Layout) spot(id string, p Point, now time.Time) {
	if s, ok := l.Nodes[id]; ok && s.Hand {
		return
	}
	l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
}

// band lays out what sits under the top agent: the sides at the two ends,
// as even as they go, each in up to two tiers (brick, up to n2 teams in the
// second), and between them the middle. The middle is first (the top
// agent's own reports, named in the team file) in one row, then the block
// of agents with no project (free), then the projects with no team in rows
// about target wide; or with beside, those rows with free to their right.
// Then the lower teams in rows below. The sides with orphans (agents to the
// right of a team's block) go left, so the top agent's pipes to them don't
// pass over their team. It returns the band and the x the top agent
// centres on. With centred, the narrow end gets room enough for that x to
// fall over the middle.
func band(sides []end, lower, first, mid []block, free *block, target float64, n2 int, beside, centred bool) (block, float64) {
	isLeft := make([]bool, len(sides))
	lw, rw := 0.0, 0.0
	for _, first := range []bool{true, false} {
		for i, e := range sides {
			if e.orphans != first {
				continue
			}
			if isLeft[i] = first || lw <= rw; isLeft[i] {
				lw += e.b.w + bunchGap
			} else {
				rw += e.b.w + bunchGap
			}
		}
	}
	var left, right []end
	for _, orph := range []bool{true, false} { // the teams with orphans first: they stay in the first tier
		for i, e := range sides {
			if e.orphans == orph && isLeft[i] {
				left = append(left, e)
			} else if e.orphans == orph {
				right = append(right, e)
			}
		}
	}
	L, R := brick(left, n2, false), brick(right, n2, true)
	var top block
	switch {
	case beside:
		top = row([]block{stack(shelves(mid, target)), *free}, bunchGap)
	case free != nil: // the block of agents with no project first, right under the named row
		top = stack(append([][]block{{*free}}, shelves(mid, target)...))
	default:
		top = stack(shelves(mid, target))
	}
	var rows [][]block // the named reports and their bunches: one row, right under the top agent
	if len(first) > 0 {
		rows = append(rows, first)
	}
	if len(top.cells) > 0 {
		rows = append(rows, []block{top})
	}
	M := stack(append(rows, shelves(lower, math.Max(target, top.w))...))
	gapL, gapR := 0.0, 0.0
	if L.w > 0 && (M.w > 0 || R.w > 0) {
		gapL = bunchGap
	}
	if R.w > 0 && M.w > 0 {
		gapR = bunchGap
	}
	padL, padR := 0.0, 0.0
	if d := math.Abs(L.w-R.w) - (M.w - CellW); centred && M.w > 0 && d > 0 {
		if L.w < R.w {
			padL = d
		} else {
			padR = d
		}
	}
	var b block
	b.add(L, padL, 0)
	mx := padL + L.w + gapL
	b.add(M, mx, 0)
	b.add(R, mx+M.w+gapR, 0)
	b.w = mx + M.w + gapR + R.w + padR
	b.h = math.Max(L.h, math.Max(M.h, R.h))
	// The top agent goes over the middle of the tiles (the margins at the
	// two ends can differ: a block keeps room for its channels).
	x0, x1 := math.Inf(1), math.Inf(-1)
	for _, c := range b.cells {
		x0, x1 = math.Min(x0, c.x), math.Max(x1, c.x+tile)
	}
	if len(b.cells) == 0 {
		return b, 0
	}
	return b, (x0 + x1) / 2
}

// shelves wraps bunches into rows: a row takes the next bunch while it stays
// within target wide.
func shelves(bs []block, target float64) [][]block {
	var rows [][]block
	var cur []block
	w := 0.0
	for _, b := range bs {
		if len(cur) > 0 && w+bunchGap+b.w > target {
			rows, cur, w = append(rows, cur), nil, 0
		}
		if len(cur) > 0 {
			w += bunchGap
		}
		cur, w = append(cur, b), w+b.w
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows
}

// stack puts rows of bunches one under another, rowGap apart, each row
// centred under the widest.
func stack(rows [][]block) block {
	var rbs []block
	var b block
	for _, r := range rows {
		rb := row(r, bunchGap)
		rbs = append(rbs, rb)
		b.w = math.Max(b.w, rb.w)
	}
	for i, rb := range rbs {
		if i > 0 {
			b.h += rowGap
		}
		b.add(rb, (b.w-rb.w)/2, b.h)
		b.h += rb.h
	}
	return b
}

// end is a team bunch at one end of the band.
type end struct {
	b       block
	orphans bool    // agents of its project to the right of its block, fed from above
	deep    bool    // one lead and its tree: it can take the second tier
	lc      float64 // its lead's centre, from the block's left
}

// brick lays out one end's team bunches: up to n2 of the last that can (one
// lead each, no orphans) take a second tier, the rest stand side by side in
// the first. The tiers are bricked: each second-tier lead sits right under a
// gap after a first-tier block (between two of them, or between the end and
// the middle), so the top agent's pipe to it drops straight down that gap,
// clear of every block. The gap at the map's outer edge isn't used: the map
// draws a pipe down a gap open to the edge close to the tiles. With mirror
// the end is laid out from the right.
func brick(es []end, n2 int, mirror bool) block {
	var t1, t2 []end
	n2 = min(n2, len(es)/2)             // a first-tier block before each
	for i := len(es) - 1; i >= 0; i-- { // the second tier from the end of the list
		if e := es[i]; e.deep && !e.orphans && len(t2) < n2 {
			t2 = append([]end{e}, t2...)
		} else {
			t1 = append([]end{e}, t1...)
		}
	}
	if mirror { // lay out from the outer (right) edge: reverse, and mirror each lead's centre
		slices.Reverse(t1)
		slices.Reverse(t2)
	}
	lc := func(e end) float64 {
		if mirror {
			return e.b.w - e.lc
		}
		return e.lc
	}
	h1 := 0.0
	for _, e := range t1 {
		h1 = math.Max(h1, e.b.h)
	}
	ty := h1 + rowGap
	type put struct {
		e    end
		x, y float64
	}
	var puts []put
	aRight, cRight := math.Inf(-1), math.Inf(-1)
	for i, a := range t1 {
		var x float64
		if i > 0 && i <= len(t2) {
			// The gap's centre: half a gap past the last first-tier block, and
			// far enough on for this second-tier block to clear the last one.
			c := t2[i-1]
			g := math.Max(aRight+bunchGap/2, cRight+bunchGap+lc(c))
			puts = append(puts, put{c, g - lc(c), ty})
			cRight = g - lc(c) + c.b.w
			x = g + bunchGap/2
		} else if !math.IsInf(aRight, -1) {
			x = aRight + bunchGap
		}
		puts = append(puts, put{a, x, 0})
		aRight = x + a.b.w
	}
	if len(t2) > 0 && len(t2) == len(t1) { // the last one under the gap between the end and the middle
		c := t2[len(t2)-1]
		g := math.Max(aRight+bunchGap/2, cRight+bunchGap+lc(c))
		puts = append(puts, put{c, g - lc(c), ty})
		// The end reaches past the gap, so the middle starts a gap further on.
		puts = append(puts, put{end{}, g + bunchGap/2 - bunchGap, 0})
	}
	x0 := 0.0 // a second-tier block may reach left of the first tier
	for _, p := range puts {
		x0 = math.Min(x0, p.x)
	}
	for i := range puts {
		puts[i].x -= x0
	}
	var b block
	for _, p := range puts {
		b.w = math.Max(b.w, p.x+p.e.b.w)
		b.h = math.Max(b.h, p.y+p.e.b.h)
	}
	for _, p := range puts {
		x := p.x
		if mirror {
			x = b.w - p.x - p.e.b.w
		}
		b.add(p.e.b, x, p.y)
	}
	return b
}

// frames sets each project's frame around its agents, unless it was moved
// by hand: only the projects in only (lower case), or all with only nil.
func frames(l *Layout, m *Map, project map[string]string, only map[string]bool, now time.Time) {
	for _, g := range m.Groups {
		k := strings.ToLower(g.Project)
		if f, ok := l.Groups[k]; ok && f.Hand || only != nil && !only[k] {
			continue
		}
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for id, p := range project {
			if s, ok := l.Nodes[id]; ok && strings.ToLower(p) == k {
				x0, y0, x1, y1 = math.Min(x0, s.X), math.Min(y0, s.Y), math.Max(x1, s.X+tile), math.Max(y1, s.Y+tile)
			}
		}
		if math.IsInf(x0, 1) {
			continue
		}
		l.Groups[k] = Frame{Project: g.Project, X: x0 - groupPad, Y: y0 - groupHead, W: x1 - x0 + 2*groupPad, H: y1 - y0 + groupHead + groupPad, At: now}
	}
}
