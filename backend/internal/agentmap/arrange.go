package agentmap

import (
	"cmp"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Arranging: where tiles go when nobody has moved them. Every tile's centre
// sits on a grid of unit (24); a tile is five units wide.
//
// One cluster per project, and one for the agents with no project. A
// project's cluster is up to four columns of cells (144 by 192), its agents
// highest rank first, each rank on rows of its own, a short row centred; the cluster of agents with no project is about a 16:9
// block. Clusters go in order of their highest rank, then by name (the one
// with no project last), side by side, 96 apart, in rows about 16:9
// overall, each row centred. So higher ranks sit higher, and most lines run
// downwards. A frame is drawn
// around each project's agents. Spots and frames moved by hand stay where
// they are, and a tile moved by hand leaves no gap.

// arrangeVersion is the arrangement Place follows. A view arranged by an
// older one is arranged again, once, keeping what was moved by hand.
const arrangeVersion = 11

// migrate brings a view from an older arrangement to this one. It reports
// whether the view needed it (and is then arranged again).
//
// Arrangements 0 to 10 laid out a team tree from the team file, which is
// gone: every automatic spot and frame goes, those moved by hand stay. The
// saved zoom and centre go too, so the map opens fitted.
func (l *Layout) migrate() bool {
	if l.Arranged >= arrangeVersion {
		return false
	}
	l.dropAuto()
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
const (
	tile = 120.0
	unit = 24.0 // the grid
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

// the spacing, in map units.
const (
	itemGap  = 96.0 // between two clusters, tile to tile
	subGap   = CellW - tile
	clusterW = 4 // a project's cluster: columns at most
)

func arrange(l *Layout, m *Map, project map[string]string, now time.Time) {
	rank := map[string]int{}
	byKey := map[string][]string{} // project, lower case ("" = none) -> agents nobody moved by hand
	for _, n := range m.Nodes {
		rank[n.ID] = n.Rank
		if !l.Nodes[n.ID].Hand {
			k := strings.ToLower(project[n.ID])
			byKey[k] = append(byKey[k], n.ID)
		}
	}
	top := map[string]int{} // each cluster's highest rank
	var keys []string
	for k, ids := range byKey {
		keys = append(keys, k)
		top[k] = rank[ids[0]]
		for _, id := range ids {
			top[k] = max(top[k], rank[id])
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(top[b], top[a]); c != 0 {
			return c
		}
		if (a == "") != (b == "") {
			if a == "" {
				return 1
			}
			return -1
		}
		return cmp.Compare(a, b)
	})
	type cluster struct {
		rows [][]string
		cols int
		w, h float64
	}
	var cs []cluster
	area, widest := 0.0, 0.0
	for _, k := range keys {
		ids := byKey[k]
		slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(rank[b], rank[a]) })
		cols := min(clusterW, len(ids))
		if k == "" {
			cols = freeCols(len(ids))
		}
		rows := levels(ids, rank, cols)
		c := cluster{rows: rows, cols: cols, w: float64(cols)*CellW - subGap, h: float64(len(rows))*CellH - (CellH - tile)}
		cs = append(cs, c)
		area += (c.w + itemGap) * (c.h + itemGap)
		widest = math.Max(widest, c.w)
	}
	// Rows of clusters, about 16:9 overall, each centred on x = 0.
	limit := math.Max(widest, math.Sqrt(area*16/9))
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
			for r, row := range c.rows {
				in := float64(c.cols-len(row)) * CellW / 2 // a short row is centred
				for k, id := range row {
					l.spot(id, Point{x + in + float64(k)*CellW, y + float64(r)*CellH}, strings.ToLower(project[id]), now)
				}
			}
			x += c.w + itemGap
		}
		y += h + CellH - tile + itemGap
		i = j
	}
	frames(l, m, project, now)
}

// levels: a cluster's rows, highest rank first. A new row starts whenever
// the rank drops, so a top agent sits above the lower ranks it is linked
// with and every line runs down, never behind a tile in its row; a rank with
// more agents than cols takes more rows.
func levels(ids []string, rank map[string]int, cols int) [][]string {
	var rows [][]string
	for n, id := range ids {
		if n == 0 || rank[id] != rank[ids[n-1]] || len(rows[len(rows)-1]) == cols {
			rows = append(rows, nil)
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], id)
	}
	return rows
}

// freeCols is the columns of the block of n agents with no project: about
// 16:9 in its cells (144 by 192), so 9 for 34 agents.
func freeCols(n int) int {
	return max(1, min(n, int(math.Ceil(math.Sqrt(float64(n)*16/9*CellH/CellW)))))
}

// spot places id at p, for its project (lower case), unless it was moved
// by hand.
func (l *Layout) spot(id string, p Point, project string, now time.Time) {
	if s, ok := l.Nodes[id]; ok && s.Hand {
		return
	}
	p = snapPoint(p)
	l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now, Project: project}
}

// frames sets each project's frame around its agents, unless it was moved
// by hand.
func frames(l *Layout, m *Map, project map[string]string, now time.Time) {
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

// writeFile replaces path with data atomically, readable by the owner only.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".map-views-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
