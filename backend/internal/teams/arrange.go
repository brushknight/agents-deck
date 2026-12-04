package teams

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Arranging: where nodes go when nobody has moved them. Each project's group
// holds its agents in levels, a team's lead above its members, at most
// MaxCols cells wide. The groups wrap into rows to fill a 16:9 screen, and
// the agents with no project sit centred above them. Spots and frames moved
// by hand stay where they are.

// arrangeVersion is the arrangement Place follows. A view arranged by an
// older one is arranged again, once, keeping what was moved by hand.
const arrangeVersion = 2

// The screen an arrangement is made for: 16:9, less the margin the map
// leaves when it fits everything (80 on each side).
const (
	screenW = 1920.0 - 160
	screenH = 1080.0 - 160
)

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

// covered says whether a tile at p would overlap a node already placed.
func (l *Layout) covered(p Point) bool {
	for _, s := range l.Nodes {
		if math.Abs(s.X-p.X) < CellW && math.Abs(s.Y-p.Y) < CellH {
			return true
		}
	}
	return false
}

// freeCell is a free cell for a new node in project k's frame, below its
// lead's row, without growing the frame. ok is false when there is none,
// or the node has no project (the rows above the groups are arranged again).
func (l *Layout) freeCell(k string) (p Point, ok bool) {
	f, has := l.Groups[k]
	if k == "" || !has {
		return Point{}, false
	}
	cols, rows := int((f.W-2*groupPad)/CellW), int((f.H-groupHead-groupPad)/CellH)
	for r := min(1, rows-1); r < rows; r++ {
		for c := range cols {
			if p = (Point{f.X + groupPad + float64(c)*CellW, f.Y + groupHead + float64(r)*CellH}); !l.covered(p) {
				return p, true
			}
		}
	}
	return Point{}, false
}

// block is a group's cells before it has a place: each node's offset from
// the frame's corner, and the frame's size.
type block struct {
	key, name string
	at        map[string]Point
	order     []string
	w, h      float64
}

// cells lays out ids (in the deck's order) as a group: in levels by how
// many of their bosses are in the group too, each level in rows of up to
// cols cells, centred.
func cells(ids []string, parent map[string]string) block {
	in := make(map[string]bool, len(ids))
	for _, id := range ids {
		in[id] = true
	}
	depth := func(id string) int {
		d := 0
		for p := parent[id]; in[p] && d < len(ids); p = parent[p] {
			d++
		}
		return d
	}
	var levels [][]string
	for _, id := range ids {
		d := depth(id)
		for len(levels) <= d {
			levels = append(levels, nil)
		}
		levels[d] = append(levels[d], id)
	}
	widest := 0
	for _, lv := range levels {
		widest = max(widest, len(lv))
	}
	cols := min(widest, MaxCols, max(1, int(math.Ceil(math.Sqrt(float64(len(ids))*1.3)))))
	b := block{at: map[string]Point{}, order: ids}
	row := 0
	for _, lv := range levels {
		for i := 0; i < len(lv); i += cols {
			chunk := lv[i:min(i+cols, len(lv))]
			off := 0.0 // a level in one row is centred; wrapped rows start at the left, leaving room at the end
			if len(lv) < cols {
				off = float64(cols-len(chunk)) * CellW / 2
			}
			for j, id := range chunk {
				b.at[id] = Point{groupPad + off + float64(j)*CellW, groupHead + float64(row)*CellH}
			}
			row++
		}
	}
	b.w, b.h = 2*groupPad+float64(cols)*CellW, groupHead+groupPad+float64(row)*CellH
	return b
}

// arrange places every node and group of m that l has no spot or frame
// for. Frames moved by hand keep their place and take their new nodes;
// the other groups wrap into rows (the row count that lets a 16:9 screen
// show them largest), and the agents with no project go centred above.
func arrange(l *Layout, m *Map, project map[string]string, now time.Time) {
	parent := make(map[string]string, len(m.Nodes))
	for _, n := range m.Nodes {
		parent[n.ID] = n.Parent
	}
	names := map[string]string{}
	for _, g := range m.Groups {
		names[strings.ToLower(g.Project)] = g.Project
	}
	members := map[string][]string{}
	var loose []string
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; ok {
			continue
		}
		if k := strings.ToLower(project[n.ID]); names[k] != "" {
			members[k] = append(members[k], n.ID)
		} else {
			loose = append(loose, n.ID)
		}
	}
	keys := make([]string, 0, len(names))
	for k := range names {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	top := 0.0 // below every frame moved by hand
	var blocks []block
	for _, k := range keys {
		b := cells(members[k], parent)
		b.key, b.name = k, names[k]
		if f, ok := l.Groups[k]; ok { // moved by hand: its new nodes go inside
			f.H = math.Max(f.H, l.put(b, Point{f.X, f.Y}, now))
			l.Groups[k] = f
			top = math.Max(top, f.Y+f.H+groupGap)
			continue
		}
		blocks = append(blocks, b)
	}
	rows := wrap(blocks, len(loose))
	width := 0.0
	for _, r := range rows {
		width = math.Max(width, rowWidth(r))
	}
	y := top
	for _, r := range rows {
		x, h := (width-rowWidth(r))/2, 0.0
		for _, b := range r {
			fh := l.put(b, Point{x, y}, now)
			l.Groups[b.key] = Frame{Project: b.name, X: x, Y: y, W: b.w, H: fh, At: now}
			x += b.w + groupGap
			h = math.Max(h, fh)
		}
		y += h + groupGap
	}
	// The agents with no project: rows centred above the groups.
	cols := max(1, min(len(loose), int(math.Max(width, CellW)/CellW)))
	for i := 0; i < len(loose); i += cols {
		chunk := loose[i:min(i+cols, len(loose))]
		x0 := (width - float64(len(chunk))*CellW + (CellW - tile)) / 2
		for j, id := range chunk {
			p := Point{math.Max(0, x0) + float64(j)*CellW, top - groupGap - float64(i/cols+1)*CellH}
			for l.covered(p) {
				p.Y -= CellH
			}
			l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
		}
	}
}

// tile is a node's size on the map.
const tile = 120.0

// put places b's nodes with the frame's corner at o. A cell a node moved
// by hand covers is skipped for the next free one, in the frame's columns.
// It returns the frame's height, grown when a skip needed another row.
func (l *Layout) put(b block, o Point, now time.Time) float64 {
	cols := max(1, int((b.w-2*groupPad)/CellW))
	h := b.h
	for _, id := range b.order {
		p := Point{o.X + b.at[id].X, o.Y + b.at[id].Y}
		for i := 0; l.covered(p); i++ { // the cells after it, row by row
			r := int((b.at[id].Y-groupHead)/CellH) + (i+1)/cols
			p = Point{o.X + groupPad + float64((i+1)%cols)*CellW, o.Y + groupHead + float64(r)*CellH}
		}
		l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
		h = math.Max(h, p.Y-o.Y+CellH+groupPad)
	}
	return h
}

func rowWidth(r []block) float64 {
	w := 0.0
	for i, b := range r {
		if i > 0 {
			w += groupGap
		}
		w += b.w
	}
	return w
}

// wrap splits blocks (in order) into rows: of every row count, the one a
// 16:9 screen shows largest, counting nLoose agents in rows above.
func wrap(blocks []block, nLoose int) [][]block {
	if len(blocks) == 0 {
		return nil
	}
	total := 0.0
	for _, b := range blocks {
		total += b.w + groupGap
	}
	var best [][]block
	bestScale := -1.0
	for k := 1; k <= len(blocks); k++ {
		target := total / float64(k)
		var rows [][]block
		var cur []block
		for _, b := range blocks {
			if len(cur) > 0 && rowWidth(append(cur, b)) > target {
				rows, cur = append(rows, cur), nil
			}
			cur = append(cur, b)
		}
		rows = append(rows, cur)
		w, h := 0.0, 0.0
		for _, r := range rows {
			rh := 0.0
			for _, b := range r {
				rh = math.Max(rh, b.h)
			}
			w, h = math.Max(w, rowWidth(r)), h+rh+groupGap
		}
		if nLoose > 0 {
			per := max(1, int(w/CellW))
			h += float64((nLoose+per-1)/per) * CellH
		}
		if s := math.Min(screenW/w, screenH/h); s > bestScale {
			best, bestScale = rows, s
		}
	}
	return best
}
