package teams

import (
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Arranging: where nodes go when nobody has moved them, as on design board
// MAP-GOLD (canvas v197, agent-map/gold/gold.py). Every tile's centre sits
// on a grid of unit (24); a tile is five units wide.
//
// The top agent (the team file's root) sits on top. Under it, 144 down,
// band A, one row: the top agent's own reports (named in the team file)
// that lead no one, nearest the middle, then the team blocks outwards, left
// and right, in the team file's order, split where the two sides come out
// most even; 96 between two of them, and a gutter of 96 right under the top
// agent. A team block is its lead over its reports in two columns, one on
// each side of a centre channel the lead sits over (four columns for more
// than 8), 48 between two columns on a side and 72 between rows, the lead
// to its first row too; each row fills inner left, then inner right, and a
// lone report in the last row sits centred under the channel, where the
// trunk ends. The pipes to the lower rows run down the channel, so it is
// 72 wide, or 12 a pipe and 24 on each side, rounded up to an odd number of
// units, so the columns' centres stay on the grid. A report with reports of
// its own stands over its own subtree beside the others. Agents of a team's
// project that report to the top agent by default (orphans) sit 72 to the
// right of its block, level with its first row, 192 apart.
//
// Band B, 144 under band A's lowest tile, is the rest: one cluster per
// project with no team (by name), then the agents with no project, side by
// side, 96 apart, centred under the top agent; their cells are 144 by 192,
// four columns for a project (fewer when it has fewer agents), and about a
// 16:9 block for the agents with no project. A group's frame is drawn
// around its agents. Spots and frames moved by hand stay where they are.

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
	unit    = 24.0 // the grid
	// snapCentre: tiles snap by their centre (on the grid, so a tile's
	// top-left is half a unit off it) rather than by their top-left corner.
	// The map's SNAP_ANCHOR is the same switch.
	snapCentre = true
)

// snap is a tile's top-left coordinate v, moved so the tile sits on the
// grid (by its centre, or its corner), halves up.
func snap(v float64) float64 {
	off := 0.0
	if snapCentre {
		off = tile / 2
	}
	return math.Floor((v+off)/unit+0.5)*unit - off
}

// snapPoint is a tile's top-left p on the grid.
func snapPoint(p Point) Point {
	return Point{snap(p.X), snap(p.Y)}
}

// MAP-GOLD's spacing, in map units.
const (
	itemGap  = 96.0  // between two blocks of a band, tile to tile
	bandGap  = 144.0 // the top agent to band A, band A to band B, tile to tile
	subGap   = CellW - tile
	clusterW = 4 // a project's cluster in band B: columns at most
)

// A team's block (MAP-GOLD, build10.py compact2() on the grid): gaps
// between tiles, and the channel down its middle.
const (
	teamColGap  = 48.0 // between two columns on one side of the channel
	teamRowGap  = 72.0 // between rows, and between the lead and its first row
	channelMin  = 72.0 // the centre channel's width at least
	channelPad  = 24.0 // and its room beside the trunk's pipes
	pipeGap     = 12.0 // between two pipes
	orphanGap   = 72.0 // from a block's right edge to the agents beside it
	orphanPitch = tile + 72
	margin      = (CellW - tile) / 2
	wideAfter   = 8 // a lead with more reports than this gets four columns, not two
)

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
	lead  float64 // a team's block: its lead's tile, from the left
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
func compact(ids []string, cols, extra int) (block, float64) {
	n := len(ids)
	if n == 0 {
		return block{}, 0
	}
	half := cols / 2
	rows := (n + cols - 1) / cols
	cc := math.Ceil(math.Max(channelMin, float64(max(0, n-cols)+extra)*pipeGap+2*channelPad)/unit) * unit
	if int(cc/unit)%2 == 0 {
		cc += unit // an odd number of units: the columns' centres stay on the grid
	}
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

// forest is a team's agents as a tree: each agent's children in it, in the
// deck's order, and how many of them sit out of its block (moved there by
// hand: their pipes take one more lane each down its channel).
type forest struct {
	kids map[string][]string
	out  map[string]int
}

// tree lays out id's subtree: id centred over its children; the children
// with no reports in a compact block in the middle, the sub-leads'
// subtrees on either side.
func (f *forest) tree(id string) block {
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
		} else if t := f.tree(k); lw <= rw {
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
		b, c := compact(leaves, cols, f.out[id])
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
	b := block{w: math.Max(under.w+shift, shift+lx+tile+margin), h: tile + teamRowGap + under.h, lead: shift + lx}
	b.cells = append(b.cells, cell{id, shift + lx, 0})
	b.add(under, shift, tile+teamRowGap)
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
	// Who goes where. A team: a lead with reports other than the top agent,
	// under it (or under no one); its block holds its whole subtree.
	var teamLeads, singles []string
	inTeam := map[string]string{} // agent -> the lead of its team
	var walk func(lead, id string)
	walk = func(lead, id string) {
		for _, k := range kids[id] {
			if _, ok := inTeam[k]; !ok && k != root {
				inTeam[k] = lead
				walk(lead, k)
			}
		}
	}
	for _, n := range m.Nodes {
		if n.ID != root && len(kids[n.ID]) > 0 && (parent[n.ID] == root || parent[n.ID] == "") {
			if _, ok := inTeam[n.ID]; !ok {
				teamLeads = append(teamLeads, n.ID)
				inTeam[n.ID] = n.ID
				walk(n.ID, n.ID)
			}
		}
	}
	// In the team file's order, then the deck's.
	at := map[string]int{}
	for i, id := range m.order {
		at[id] = i + 1
	}
	sort.SliceStable(teamLeads, func(i, j int) bool {
		a, b := at[teamLeads[i]], at[teamLeads[j]]
		return a != 0 && (b == 0 || a < b)
	})
	proj := func(id string) string { return strings.ToLower(project[id]) }
	teamOf := map[string]string{} // project, lower case -> its first team's lead
	for _, lead := range teamLeads {
		if k := proj(lead); k != "" && teamOf[k] == "" {
			teamOf[k] = lead
		}
	}
	orphans := map[string][]string{}
	byKey := map[string][]string{} // band B: project, lower case ("" = none) -> agents
	for _, n := range m.Nodes {
		id := n.ID
		if id == root || inTeam[id] != "" || l.Nodes[id].Hand {
			continue
		}
		switch {
		case root != "" && parent[id] == root && !defaults[id]:
			singles = append(singles, id)
		case teamOf[proj(id)] != "":
			orphans[teamOf[proj(id)]] = append(orphans[teamOf[proj(id)]], id)
		default:
			byKey[proj(id)] = append(byKey[proj(id)], id)
		}
	}

	// Band A's items, each a block whose cells are top-left corners; lx is
	// where its top-row centre goes (a team's lead, a single's tile).
	type item struct {
		b  block
		lx float64
	}
	// Tiles moved by hand stay out of the layout: no gap where they were.
	f := &forest{kids: map[string][]string{}, out: map[string]int{}}
	for id, ks := range kids {
		for _, k := range ks {
			if l.Nodes[k].Hand {
				f.out[id]++
			} else {
				f.kids[id] = append(f.kids[id], k)
			}
		}
	}
	team := func(lead string) item {
		b := f.tree(lead)
		lx := b.lead + tile/2
		// Its orphans, 72 right of the block, level with its first row.
		x := b.w - margin + orphanGap
		for _, id := range orphans[lead] {
			b.cells = append(b.cells, cell{id, x, tile + teamRowGap})
			x += orphanPitch
			b.w = x - orphanPitch + tile + margin
		}
		return item{b, lx}
	}
	single := func(id string) item {
		return item{block{w: CellW, h: CellH, cells: []cell{{id, margin, 0}}}, CellW / 2}
	}
	// Split the teams where the sides come out most even: the singles in the
	// middle, the first half of them on the left.
	nl := (len(singles) + 1) / 2
	var tb []item
	for _, lead := range teamLeads {
		tb = append(tb, team(lead))
	}
	width := func(is []item) float64 {
		w := 0.0
		for _, it := range is {
			w += it.b.w - 2*margin + itemGap
		}
		return w
	}
	var ss []item
	for _, id := range singles {
		ss = append(ss, single(id))
	}
	split, best := 0, math.Inf(1)
	for k := 0; k <= len(tb); k++ {
		if d := math.Abs(width(ss[:nl]) + width(tb[:k]) - width(ss[nl:]) - width(tb[k:])); d < best-0.5 {
			split, best = k, d
		}
	}
	// From the gutter under the top agent outwards: on the left the singles
	// (the first nearest), then the teams from the split back to the first.
	var right []item
	leftIn := append([]item{}, ss[:nl]...) // nearest the gutter first
	for i := split - 1; i >= 0; i-- {
		leftIn = append(leftIn, tb[i])
	}
	right = append(append(right, ss[nl:]...), tb[split:]...)
	topY := snap(0)             // the top agent's tile: its centre at y 72
	ay := topY + tile + bandGap // band A: centres at y 336
	bottom := ay - bandGap      // band A's lowest tile edge
	if root == "" {
		ay = 0
	}
	put := func(it item, x0 float64) {
		// The block's left tile edge at x0, with its top-row centre on the grid.
		dx := snap(x0+it.lx-margin-tile/2) + tile/2 - it.lx
		for _, c := range it.b.cells {
			l.spot(c.id, Point{dx + c.x, ay + c.y}, now)
			bottom = math.Max(bottom, ay+c.y+tile)
		}
	}
	x := -itemGap / 2
	for _, it := range leftIn {
		x -= it.b.w - 2*margin
		put(it, x)
		x -= itemGap
	}
	x = itemGap / 2
	for _, it := range right {
		put(it, x)
		x += it.b.w - 2*margin + itemGap
	}
	if root != "" {
		l.spot(root, Point{-tile / 2, topY}, now)
	}

	// Band B: a cluster per project with no team, by name, then the agents
	// with no project; left aligned rows in cells, centred under the top agent.
	var keys []string
	for k := range byKey {
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(byKey[""]) > 0 {
		keys = append(keys, "")
	}
	type cluster struct {
		ids  []string
		cols int
	}
	var cs []cluster
	total := 0.0
	for _, k := range keys {
		ids := byKey[k]
		cols := min(clusterW, len(ids))
		if k == "" {
			cols = freeCols(len(ids))
		}
		cs = append(cs, cluster{ids, cols})
		total += float64(cols)*CellW - subGap + itemGap
	}
	by := bottom + bandGap
	if root == "" && len(teamLeads)+len(singles) == 0 {
		by = 0
	}
	x = -(total - itemGap) / 2
	for _, c := range cs {
		for i, id := range c.ids {
			r, k := i/c.cols, i%c.cols
			l.spot(id, Point{x + float64(k)*CellW, by + float64(r)*CellH}, now)
		}
		x += float64(c.cols)*CellW - subGap + itemGap
	}
	frames(l, m, project, nil, now)
}

// freeCols is the columns of the block of n agents with no project: about
// 16:9 in its cells (144 by 192), so 9 for 34 agents.
func freeCols(n int) int {
	return max(1, min(n, int(math.Ceil(math.Sqrt(float64(n)*16/9*CellH/CellW)))))
}

// spot places id at p, unless it was moved by hand.
func (l *Layout) spot(id string, p Point, now time.Time) {
	if s, ok := l.Nodes[id]; ok && s.Hand {
		return
	}
	p = snapPoint(p)
	l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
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
