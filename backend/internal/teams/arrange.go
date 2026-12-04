package teams

import (
	"math"
	"strings"
	"time"
)

// Arranging: where nodes go when nobody has moved them. The team file's
// hierarchy is a tree: the top agent at the top, each agent's reports in a
// row below it, every subtree centred under its parent and clear of its
// neighbours. Agents not in the team file are unassigned: they sit in a
// compact grid to the right of the tree. Spots and frames moved by hand stay
// where they are.

// arrangeVersion is the arrangement Place follows. A view arranged by an
// older one is arranged again, once, keeping what was moved by hand.
const arrangeVersion = 3

// The first layout (arrangement 1): every group in one row at y 0, 4 cells
// of 240 by 160 wide, and the agents with no project in rows of 8 above.
const (
	oldCellW  = 240.0
	oldCellH  = 160.0
	oldGroupW = 2*groupPad + 4*oldCellW
	oldLoose  = 8
	oldGap    = 80.0
)

// migrate marks what a view from before arranging had: a spot or frame
// where the first layout put it was placed automatically, anything else was
// moved by hand. It reports whether the view needed it.
func (l *Layout) migrate() bool {
	if l.Arranged >= arrangeVersion {
		return false
	}
	if l.Arranged > 0 { // a later arrangement already marked what was moved by hand
		l.Arranged = arrangeVersion
		return true
	}
	for id, s := range l.Nodes {
		if !s.Hand && !l.oldAuto(s) {
			s.Hand = true
			l.Nodes[id] = s
		}
	}
	for k, f := range l.Groups {
		if !f.Hand && !(f.Y == 0 && f.W == oldGroupW) {
			f.Hand = true
			l.Groups[k] = f
		}
	}
	l.Arranged = arrangeVersion
	return true
}

// oldAuto says whether s sits exactly where the first layout put nodes: a
// cell of a first-layout frame, or a cell of the rows above them.
func (l *Layout) oldAuto(s Spot) bool {
	on := func(v, cell float64) bool { return v >= 0 && math.Mod(v, cell) == 0 }
	for _, f := range l.Groups {
		if f.Y == 0 && f.W == oldGroupW {
			x, y := s.X-f.X-groupPad, s.Y-f.Y-groupHead
			if on(x, oldCellW) && on(y, oldCellH) && x < f.W && y < f.H {
				return true
			}
		}
	}
	return s.Y < 0 && on(s.X, oldCellW) && s.X < oldLoose*oldCellW && on(-s.Y-oldGap, oldCellH)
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

// tile is a node's size on the map.
const tile = 120.0

// Spacing of the tree, in map units.
const (
	treeGap    = 60.0  // between neighbouring subtrees, on top of a cell's own gap
	looseGap   = 240.0 // between the tree and the unassigned agents
	looseCols  = 6     // the unassigned grid's width, in cells
	maxWrap    = 6     // reports with no reports of their own wrap in rows of at most this many
	unassigned = RoleSolo
)

// subtree is one node's part of the tree: its reports, and the room it all takes.
type subtree struct {
	id   string
	kids []*subtree
	grid bool // the reports are leaves in rows of wrap, not subtrees side by side
	wrap int
	w, h float64
}

// The screen a tree is fitted to: 16:9, less the margin the map leaves
// around a fit (80 on each side).
const (
	screenW = 1920.0 - 160
	screenH = 1080.0 - 160
)

// grow builds id's subtree from kids (parent id -> report ids, in the deck's order).
func grow(id string, kids map[string][]string, seen map[string]bool, wrap int) *subtree {
	seen[id] = true
	t := &subtree{id: id, wrap: wrap}
	leaves := true
	for _, k := range kids[id] {
		if seen[k] {
			continue // a loop in the team file: each node is drawn once
		}
		c := grow(k, kids, seen, wrap)
		t.kids = append(t.kids, c)
		leaves = leaves && len(c.kids) == 0
	}
	switch {
	case len(t.kids) == 0:
		t.w, t.h = CellW, CellH
	case leaves && len(t.kids) > wrap:
		t.grid = true
		rows := (len(t.kids) + wrap - 1) / wrap
		t.w, t.h = float64(wrap)*CellW, CellH*float64(1+rows)
	default:
		for i, c := range t.kids {
			if i > 0 {
				t.w += treeGap
			}
			t.w += c.w
			t.h = math.Max(t.h, c.h)
		}
		t.w, t.h = math.Max(t.w, CellW), t.h+CellH
	}
	return t
}

// place puts t with its room's top-left corner at (x, y). It returns the x
// its top node is drawn at (where it would be, if it was moved by hand).
func (l *Layout) place(t *subtree, x, y float64, now time.Time) float64 {
	if t.grid || len(t.kids) == 0 {
		l.spot(t.id, Point{x + t.w/2 - tile/2, y}, now)
	}
	if t.grid {
		for i, c := range t.kids {
			row := i / t.wrap
			n := min(t.wrap, len(t.kids)-row*t.wrap) // a short last row is centred too
			x0 := x + (t.w-float64(n)*CellW)/2
			l.spot(c.id, Point{x0 + float64(i%t.wrap)*CellW + (CellW-tile)/2, y + CellH*float64(1+row)}, now)
		}
	}
	if t.grid || len(t.kids) == 0 {
		return x + t.w/2 - tile/2
	}
	cx := x
	if w := t.kidsWidth(); w < t.w {
		cx += (t.w - w) / 2
	}
	first, last := 0.0, 0.0
	for i, c := range t.kids {
		kx := l.place(c, cx, y+CellH, now)
		if i == 0 {
			first = kx
		}
		last = kx
		cx += c.w + treeGap
	}
	// Over its reports' tiles, as a tidy tree draws it.
	l.spot(t.id, Point{(first + last) / 2, y}, now)
	return (first + last) / 2
}

func (t *subtree) kidsWidth() float64 {
	w := 0.0
	for i, c := range t.kids {
		if i > 0 {
			w += treeGap
		}
		w += c.w
	}
	return w
}

// spot places id at p, unless it was moved by hand.
func (l *Layout) spot(id string, p Point, now time.Time) {
	if s, ok := l.Nodes[id]; ok && s.Hand {
		return
	}
	l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
}

// arrange places every node and group of m that nobody moved by hand: the
// tree from the team file, then the unassigned agents in rows to its right,
// then each project's frame around its agents.
func arrange(l *Layout, m *Map, project map[string]string, now time.Time) {
	in := make(map[string]bool, len(m.Nodes))
	for _, n := range m.Nodes {
		in[n.ID] = true
	}
	kids := map[string][]string{}
	var roots, loose []string
	for _, n := range m.Nodes {
		switch {
		case n.Role == unassigned:
			loose = append(loose, n.ID)
		case n.Parent != "" && in[n.Parent] && n.Parent != n.ID:
			kids[n.Parent] = append(kids[n.Parent], n.ID)
		default:
			roots = append(roots, n.ID)
		}
	}
	// The trees, for a wrap of reports: roots in the deck's order, then
	// anything in a loop with no way in from a root.
	forest := func(wrap int) []*subtree {
		seen := map[string]bool{}
		var out []*subtree
		for _, r := range roots {
			if !seen[r] {
				out = append(out, grow(r, kids, seen, wrap))
			}
		}
		for _, n := range m.Nodes {
			if !seen[n.ID] && n.Role != unassigned {
				out = append(out, grow(n.ID, kids, seen, wrap))
			}
		}
		return out
	}
	// The wrap that shows the trees largest on a 16:9 screen; the wider
	// one when two come within 5% (rows of reports read better).
	var trees []*subtree
	best := 0.0
	for wrap := maxWrap; wrap >= 2; wrap-- {
		f := forest(wrap)
		w, h := 0.0, 0.0
		for i, t := range f {
			if i > 0 {
				w += treeGap
			}
			w, h = w+t.w, math.Max(h, t.h)
		}
		if s := math.Min(screenW/math.Max(w, 1), screenH/math.Max(h, 1)); trees == nil || s > best*1.05 {
			trees, best = f, s
		}
	}
	x := 0.0
	for _, t := range trees {
		l.place(t, x, 0, now)
		x += t.w + treeGap
	}
	x0 := 0.0
	if x > 0 {
		x0 = x - treeGap + looseGap
	}
	for i, id := range loose {
		l.spot(id, Point{x0 + float64(i%looseCols)*CellW, float64(i/looseCols) * CellH}, now)
	}
	// Each project's frame: around its agents, unless moved by hand.
	for _, g := range m.Groups {
		k := strings.ToLower(g.Project)
		if f, ok := l.Groups[k]; ok && f.Hand {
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
