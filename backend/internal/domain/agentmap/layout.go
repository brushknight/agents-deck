package agentmap

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
)

// Laying out: where tiles go when nobody has placed them. Every tile's
// centre sits on a grid of unit (24); a tile is five units wide.
//
// One cluster per project, and one for the agents with no project. A
// project's cluster is up to four columns of cells (144 by 192), filled row
// by row in the deck's order, a short last row centred; the cluster of
// agents with no project is about a 16:9 block. Clusters go by project name
// (the one with no project last), side by side, 96 apart, in rows about
// 16:9 overall, each row centred.

const (
	tile     = 120.0 // a tile, square
	unit     = 24.0  // the grid
	CellW    = 144.0 // a tile's cell: the tile and the gap beside it
	CellH    = 192.0 // taller: the project tag above the tile, and 72 between two rows
	itemGap  = 96.0  // between two clusters, tile to tile
	clusterW = 4     // a project's cluster: columns at most
	tagRoom  = 26.0  // the project tag above a tile
	air      = unit  // the least gap Tidy up leaves round a tile and its tag (the page's DROP_AIR)
)

// snap is a tile's top-left coordinate v, moved so the tile's centre sits
// on the grid (the page's SNAP_ANCHOR), halves up.
func snap(v float64) float64 {
	return math.Floor((v+tile/2)/unit+0.5)*unit - tile/2
}

func snapPoint(p Point) Point { return Point{snap(p.X), snap(p.Y)} }

// arrange lays out agents in spots: every one not dragged by hand, or with
// all every one. Dragged tiles stay, and a laid out tile that would sit on
// one moves to the nearest free spot.
func arrange(spots map[string]Spot, agents []Agent, all bool) {
	// A spot stays where it is when it was dragged (unless all), or when
	// it is another machine's agent's (an id with "@") that agents doesn't
	// list: one this deck doesn't list yet (its machine's map placed it
	// first) isn't removed from the map, and the rest are laid out around
	// it. Only its own machine removes it. A spot of this machine's own
	// agent that agents doesn't list is gone (an agent that left without
	// Remove: a session started elsewhere), as before.
	listed := make(map[string]bool, len(agents))
	for _, a := range agents {
		listed[a.ID] = true
	}
	hand := map[string]Spot{}
	for id, s := range spots {
		if (s.Hand && !all) || (!listed[id] && strings.Contains(id, "@")) {
			hand[id] = s
		}
	}
	clear(spots)
	byKey := map[string][]string{} // project, lower case ("" = none) -> agents to lay out
	var keys []string
	for _, a := range agents {
		if _, ok := hand[a.ID]; ok {
			continue
		}
		k := strings.ToLower(a.Project)
		if byKey[k] == nil {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], a.ID)
	}
	slices.SortFunc(keys, func(a, b string) int {
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return cmp.Compare(a, b)
	})
	type cluster struct {
		key  string
		cols int
		w, h float64
	}
	var cs []cluster
	area, widest := 0.0, 0.0
	for _, k := range keys {
		n := len(byKey[k])
		cols := min(clusterW, n)
		if k == "" {
			cols = freeCols(n)
		}
		rows := (n + cols - 1) / cols
		c := cluster{key: k, cols: cols, w: float64(cols)*CellW - (CellW - tile), h: float64(rows)*CellH - (CellH - tile)}
		cs = append(cs, c)
		area += (c.w + itemGap) * (c.h + itemGap)
		widest = math.Max(widest, c.w)
	}
	// Rows of clusters, about 16:9 overall, each centred on x = 0.
	limit := math.Max(widest, math.Sqrt(area*16/9))
	var laid []string
	y := 0.0
	for i := 0; i < len(cs); {
		j, w, h := i, 0.0, 0.0
		for j < len(cs) && (j == i || w+itemGap+cs[j].w <= limit) {
			if j > i {
				w += itemGap
			}
			w += cs[j].w
			h = math.Max(h, cs[j].h)
			j++
		}
		x := -w / 2
		for _, c := range cs[i:j] {
			ids := byKey[c.key]
			for n, id := range ids {
				r, col := n/c.cols, n%c.cols
				in := 0.0
				if left := len(ids) - r*c.cols; left < c.cols {
					in = float64(c.cols-left) * CellW / 2 // a short row is centred
				}
				q := snapPoint(Point{x + in + float64(col)*CellW, y + float64(r)*CellH})
				spots[id] = Spot{X: q.X, Y: q.Y, Project: c.key}
				laid = append(laid, id)
			}
			x += c.w + itemGap
		}
		y += h + CellH - tile + itemGap
		i = j
	}
	// Dragged tiles back, and laid out tiles off them, a project's tiles as
	// one group: never split round another project's tiles.
	done := make(map[string]Spot, len(spots))
	for id, s := range hand {
		spots[id] = s
		done[id] = s
	}
	for i := 0; i < len(laid); {
		key := spots[laid[i]].Project
		j := i
		for j < len(laid) && spots[laid[j]].Project == key {
			j++
		}
		group := laid[i:j]
		i = j
		ps := make([]Point, len(group))
		for k, id := range group {
			ps[k] = Point{spots[id].X, spots[id].Y}
		}
		if slices.ContainsFunc(ps, func(p Point) bool { return !free(done, p) }) {
			if slices.ContainsFunc(slices.Collect(maps.Values(hand)), func(h Spot) bool { return h.Project == key }) {
				// Next to the project's tiles placed by hand, one by one.
				for k, id := range group {
					ps[k] = nearProject(done, key)
					done[id] = Spot{X: ps[k].X, Y: ps[k].Y, Project: key}
				}
			} else {
				ps = nearestFree(ps, done)
			}
		}
		for k, id := range group {
			s := spots[id]
			s.X, s.Y = ps[k].X, ps[k].Y
			spots[id] = s
			done[id] = s
		}
	}
}

// freeCols is the columns of the block of n agents with no project: about
// 16:9 in its cells (144 by 192), so 9 for 34 agents.
func freeCols(n int) int {
	return max(1, min(n, int(math.Ceil(math.Sqrt(float64(n)*16/9*CellH/CellW)))))
}

// nearProject is a free cell next to the tiles of a project (own, lower
// case; "" = the agents with no project): one cell step from any of them
// (CellW across, CellH down), never above the project's top row, then the
// next ring out, up to 12. A dragged tile counts only when it sits within
// two cell steps of one laid out, so one dragged far away doesn't pull new
// agents after it; when every tile of the project was dragged, they all
// count. Among the cells of one ring: a column the project already
// uses first (it grows down), then the row nearest its top, then right of
// its first tile before left (as a cluster fills), the column nearest that
// tile, and left before right. With no tiles of its project, or no free
// cell in 12 rings, past the right end of the map.
func nearProject(spots map[string]Spot, own string) Point {
	var auto, hand []Point
	for _, s := range spots {
		if s.Project != own {
			continue
		}
		if s.Hand {
			hand = append(hand, Point{s.X, s.Y})
		} else {
			auto = append(auto, Point{s.X, s.Y})
		}
	}
	anchors := auto
	for _, h := range hand {
		if slices.ContainsFunc(auto, func(a Point) bool {
			return math.Abs(a.X-h.X) <= 2*CellW && math.Abs(a.Y-h.Y) <= 2*CellH
		}) {
			anchors = append(anchors, h)
		}
	}
	if len(auto) == 0 {
		anchors = hand // every tile of it placed by hand: next to those
	}
	if len(anchors) == 0 {
		return snapPoint(freeEnd(spots))
	}
	slices.SortFunc(anchors, func(a, b Point) int {
		if a.Y != b.Y {
			return cmp.Compare(a.Y, b.Y)
		}
		return cmp.Compare(a.X, b.X)
	})
	top, first := anchors[0].Y, anchors[0].X
	cols := map[float64]bool{}
	for _, a := range anchors {
		cols[a.X] = true
	}
	for r := 1; r <= 12; r++ {
		seen := map[Point]bool{}
		var cells []Point
		for _, a := range anchors {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					q := snapPoint(Point{a.X + float64(dx)*CellW, a.Y + float64(dy)*CellH})
					if max(abs(dx), abs(dy)) == r && q.Y >= top && !seen[q] {
						seen[q] = true
						cells = append(cells, q)
					}
				}
			}
		}
		slices.SortFunc(cells, func(a, b Point) int {
			if ca, cb := cols[a.X], cols[b.X]; ca != cb {
				if ca {
					return -1
				}
				return 1
			}
			if a.Y != b.Y {
				return cmp.Compare(a.Y, b.Y)
			}
			if ra, rb := a.X >= first, b.X >= first; ra != rb {
				if ra {
					return -1
				}
				return 1
			}
			if da, db := math.Abs(a.X-first), math.Abs(b.X-first); da != db {
				return cmp.Compare(da, db)
			}
			return cmp.Compare(a.X, b.X)
		})
		for _, q := range cells {
			if free(spots, q) {
				return q
			}
		}
	}
	return snapPoint(freeEnd(spots))
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// free says whether a tile at p, with its tag, keeps clear of every saved
// spot's tile and tag by air, as a drop does.
func free(spots map[string]Spot, p Point) bool {
	for _, s := range spots {
		if crowds(p, Point{s.X, s.Y}) {
			return false
		}
	}
	return true
}

// freeEnd is a spot past the right end of every tile, level with the top
// row.
func freeEnd(spots map[string]Spot) Point {
	x1, y0 := math.Inf(-1), math.Inf(1)
	for _, s := range spots {
		x1, y0 = math.Max(x1, s.X+tile), math.Min(y0, s.Y)
	}
	if math.IsInf(x1, -1) {
		return Point{}
	}
	return Point{x1 + itemGap, y0}
}

// crowds says whether tiles at a and b, each with its tag above, overlap or
// sit closer than air: flush tiles leave no room for a line between them.
func crowds(a, b Point) bool {
	return math.Abs(a.X-b.X) < tile+air && a.Y-tagRoom < b.Y+tile+air && b.Y-tagRoom < a.Y+tile+air
}

// nearestFree is the group of tiles ps moved by the least, on rings a grid
// step apart, so that none crowds a tile in spots.
func nearestFree(ps []Point, spots map[string]Spot) []Point {
	p := ps[0]
	for r := 1; r <= 400; r++ {
		var ring []Point
		for i := -r; i <= r; i++ {
			ring = append(ring, Point{p.X + float64(i)*unit, p.Y - float64(r)*unit}, Point{p.X + float64(i)*unit, p.Y + float64(r)*unit})
			if i > -r && i < r {
				ring = append(ring, Point{p.X - float64(r)*unit, p.Y + float64(i)*unit}, Point{p.X + float64(r)*unit, p.Y + float64(i)*unit})
			}
		}
		slices.SortStableFunc(ring, func(a, b Point) int {
			return cmp.Compare(math.Hypot(a.X-p.X, a.Y-p.Y), math.Hypot(b.X-p.X, b.Y-p.Y))
		})
		for _, q := range ring {
			moved := make([]Point, len(ps))
			for k, o := range ps {
				moved[k] = Point{o.X + q.X - p.X, o.Y + q.Y - p.Y}
			}
			if !slices.ContainsFunc(moved, func(m Point) bool { return !free(spots, m) }) {
				return moved
			}
		}
	}
	return ps
}
