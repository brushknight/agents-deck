package teams

import (
	"math"
	"strings"
	"time"
)

// Arranging: where nodes go when nobody has moved them. Agents bunch by
// deck project, like grapes: each project a compact bunch, its team's lead
// on top and the rest below; agents with no project make a bunch of their
// own. The top agent sits above them all, and the bunches wrap into rows
// that fill a 16:9 screen. Spots and frames moved by hand stay where they
// are.

// arrangeVersion is the arrangement Place follows. A view arranged by an
// older one is arranged again, once, keeping what was moved by hand.
const arrangeVersion = 7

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

// tile is a node's size on the map.
const tile = 120.0

// Spacing, in map units.
const (
	bunchGap = 90.0 // between bunches, on top of a cell's own gap
	rowGap   = 90.0 // between rows of bunches
	maxCols  = 8    // a bunch is at most this many tiles wide
)

// The screen the bunches are fitted to: 16:9, less the margin the map
// leaves around a fit (80 on each side).
const (
	screenW = 1920.0 - 160
	screenH = 1080.0 - 160
)

// bunch is one project's agents: its lead (or "") and the others, in order.
type bunch struct {
	lead    string
	members []string
	cols    int
	w, h    float64
}

// size sets b's width and height for a bunch at most cols tiles wide.
func (b *bunch) size(cols int) {
	b.cols = max(1, min(cols, len(b.members)))
	rows := (len(b.members) + b.cols - 1) / b.cols
	if b.lead != "" {
		rows++
		b.cols = max(b.cols, 1)
	}
	b.w, b.h = float64(b.cols)*CellW, float64(rows)*CellH
}

// spot places id at p, unless it was moved by hand.
func (l *Layout) spot(id string, p Point, now time.Time) {
	if s, ok := l.Nodes[id]; ok && s.Hand {
		return
	}
	l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
}

// put places b with its top-left corner at (x, y): the lead centred on top,
// the members in rows below, each row centred.
func (l *Layout) put(b *bunch, x, y float64, now time.Time) {
	cx := func(n int) float64 { return x + (b.w-float64(n)*CellW)/2 + (CellW-tile)/2 }
	if b.lead != "" {
		l.spot(b.lead, Point{cx(1), y}, now)
		y += CellH
	}
	for i, id := range b.members {
		row := i / b.cols
		n := min(b.cols, len(b.members)-row*b.cols)
		l.spot(id, Point{cx(n) + float64(i%b.cols)*CellW, y + float64(row)*CellH}, now)
	}
}

// arrange places every node and group of m that nobody moved by hand.
func arrange(l *Layout, m *Map, project map[string]string, now time.Time) {
	kids := map[string][]string{}
	in := map[string]bool{}
	for _, n := range m.Nodes {
		in[n.ID] = true
	}
	for _, n := range m.Nodes {
		if n.Parent != "" && in[n.Parent] {
			kids[n.Parent] = append(kids[n.Parent], n.ID)
		}
	}
	// The top agent: a lead with no parent, the one with the most reports.
	root := ""
	for _, n := range m.Nodes {
		if n.Parent == "" && n.Role == RoleLead && (root == "" || len(kids[n.ID]) > len(kids[root])) {
			root = n.ID
		}
	}
	// The bunches, by project (lower case; "" = no project), in the deck's order.
	byKey := map[string][]string{}
	var keys []string
	for _, n := range m.Nodes {
		if n.ID == root {
			continue
		}
		k := strings.ToLower(project[n.ID])
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], n.ID)
	}
	bunches := make([]*bunch, 0, len(keys))
	order := map[*bunch]int{}
	for _, k := range keys {
		ids := byKey[k]
		b := &bunch{}
		// Its lead: a team lead in the project (one with reports here),
		// the one reporting to the top agent first.
		for _, id := range ids {
			if k != "" && len(kids[id]) > 0 && (b.lead == "" || parentOf(m, id) == root && parentOf(m, b.lead) != root) {
				b.lead = id
			}
		}
		mine := map[string]bool{}
		for _, id := range kids[b.lead] { // the lead's reports first
			if strings.ToLower(project[id]) == k && id != b.lead {
				mine[id] = true
				b.members = append(b.members, id)
			}
		}
		// Then the others: those with a boss on the map first, so their lines stay short.
		for _, linked := range []bool{true, false} {
			for _, id := range ids {
				if id != b.lead && !mine[id] && (parentOf(m, id) != "" && in[parentOf(m, id)]) == linked {
					b.members = append(b.members, id)
				}
			}
		}
		// Bunches with a team first, then the other projects, then the agents with no project.
		switch {
		case b.lead != "":
			order[b] = 0
		case k != "":
			order[b] = 1
		default:
			order[b] = 2
		}
		bunches = append(bunches, b)
	}
	sortStable(bunches, func(a, b *bunch) bool { return order[a] < order[b] })
	rows := fill(bunches)
	width := 0.0
	for _, r := range rows {
		width = math.Max(width, rowWidth(r))
	}
	if root != "" {
		l.spot(root, Point{width/2 - tile/2, 0}, now)
	}
	y := 0.0
	if root != "" {
		y = CellH + rowGap/2
	}
	for _, r := range rows {
		x, h := (width-rowWidth(r))/2, 0.0
		for _, b := range r {
			l.put(b, x, y, now)
			x += b.w + bunchGap
			h = math.Max(h, b.h)
		}
		y += h + rowGap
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

func parentOf(m *Map, id string) string {
	for _, n := range m.Nodes {
		if n.ID == id {
			return n.Parent
		}
	}
	return ""
}

// sortStable sorts bs by less, keeping the order of equals.
func sortStable(bs []*bunch, less func(a, b *bunch) bool) {
	for i := 1; i < len(bs); i++ {
		for j := i; j > 0 && less(bs[j], bs[j-1]); j-- {
			bs[j], bs[j-1] = bs[j-1], bs[j]
		}
	}
}

func rowWidth(r []*bunch) float64 {
	w := 0.0
	for i, b := range r {
		if i > 0 {
			w += bunchGap
		}
		w += b.w
	}
	return w
}

// fill sizes the bunches and wraps them into rows: of every bunch width
// (2 to maxCols tiles) and row count, the one a 16:9 screen shows largest.
func fill(bunches []*bunch) [][]*bunch {
	if len(bunches) == 0 {
		return nil
	}
	var best [][]*bunch
	bestCols, bestScale := 0, -1.0
	for cols := 2; cols <= maxCols; cols++ {
		total := 0.0
		for _, b := range bunches {
			b.size(cols)
			total += b.w + bunchGap
		}
		for k := 1; k <= len(bunches); k++ {
			target := total / float64(k)
			var rows [][]*bunch
			var cur []*bunch
			for _, b := range bunches {
				if len(cur) > 0 && rowWidth(append(cur, b)) > target {
					rows, cur = append(rows, cur), nil
				}
				cur = append(cur, b)
			}
			rows = append(rows, cur)
			w, h := 0.0, CellH+rowGap/2 // the top agent's row
			for _, r := range rows {
				rh := 0.0
				for _, b := range r {
					rh = math.Max(rh, b.h)
				}
				w, h = math.Max(w, rowWidth(r)), h+rh+rowGap
			}
			if s := math.Min(screenW/w, screenH/h); s > bestScale*1.02 {
				best, bestCols, bestScale = rows, cols, s
			}
		}
	}
	for _, b := range bunches {
		b.size(bestCols)
	}
	return best
}
