package agentmap

import (
	"cmp"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

// Placing: what a read of the map does to the positions.
//
//   - A view never laid out (or from an older arrangement, or after Tidy up
//     or Re-arrange all) is laid out in full (arrange).
//   - After that, tiles stay. A new agent gets the free cell nearest its
//     project's tiles; one with no project, nearest the agents with no
//     project; the first of its kind, past the right end of the map. An
//     agent whose project changed moves the same way, once, dragged or not.
//     A link or rank changing moves nothing.
//   - Right after a full layout, tiles nobody dragged that overlap move
//     apart (unstack). Any other read leaves them as they are. Dragged
//     tiles never move, except for a project change.
//   - Only the read that opens the map (GET /v1/map?open=1) saves, only
//     when something changed, and only for a caller that sees the whole
//     deck. With the deck settled, it also forgets the spots of agents gone
//     from it (prune). Every other read shows the same placement and saves
//     nothing.

// Place places m as the map opens and saves what changed. deck is every
// agent on the deck, nil while the deck isn't settled: spots of agents not
// on it are forgotten, a dragged one after handKeep. project maps an agent
// id to its project's name ("" = none).
func (v *Views) Place(name string, m *Map, project map[string]string, deck map[string]bool, now time.Time) {
	v.place(name, m, project, deck, now, true)
}

// Show places m as Place would, and saves nothing: every read but the one
// that opens the map, and event: map.
func (v *Views) Show(name string, m *Map, project map[string]string, now time.Time) {
	v.place(name, m, project, nil, now, false)
}

func (v *Views) place(name string, m *Map, project map[string]string, deck map[string]bool, now time.Time, save bool) {
	now = now.UTC()
	v.mu.Lock()
	was := v.doc.Views[name].normal()
	l := was.clone()
	placeAll(&l, m, project, now)
	if save && deck != nil {
		l.prune(deck, now)
	}
	// Saved only when something changed: a read that places every tile
	// where it was writes nothing.
	if !save || reflect.DeepEqual(was, l) || !ValidView(name) || len(v.doc.Views) >= MaxViews && v.doc.Views[name].Nodes == nil {
		v.mu.Unlock()
	} else {
		_ = v.commit(name, l) // a failed write places them again next time
	}
	m.View.Zoom, m.View.Center, m.View.Arranged = l.Zoom, l.Center, l.Arranged
	keys := make([]string, 0, len(l.Groups))
	for k := range l.Groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	shown := map[string]bool{}
	for _, g := range m.Groups {
		shown[strings.ToLower(g.Project)] = true
	}
	m.Groups = m.Groups[:0]
	for _, k := range keys {
		if f := l.Groups[k]; shown[k] {
			m.Groups = append(m.Groups, Group{Project: f.Project, X: f.X, Y: f.Y, W: f.W, H: f.H})
		}
	}
	for i := range m.Nodes {
		s := l.Nodes[m.Nodes[i].ID]
		m.Nodes[i].X, m.Nodes[i].Y = s.X, s.Y
	}
}

// placeAll gives every node of m a spot and every project a frame (see
// Placing above).
func placeAll(l *Layout, m *Map, project map[string]string, now time.Time) {
	before := l.clone()
	if migrated := l.migrate(); migrated || l.Rearrange || len(l.Nodes) == 0 {
		l.dropAuto()
		arrange(l, m, project, now)
		l.Rearrange = false
		unstack(l, m, now)
		if migrated {
			stampHand(l, m, project)
		}
	} else {
		placeNew(l, m, project, now)
	}
	frames(l, m, project, now)
	keepStamps(l, &before)
}

// stampHand gives every dragged spot with no project stamp its agent's
// project now, without moving it. Views from an older arrangement (the team
// map's) saved dragged spots with no stamp; unstamped, the next read would
// take each one in a project for a project change and move it.
func stampHand(l *Layout, m *Map, project map[string]string) {
	for _, n := range m.Nodes {
		if s, ok := l.Nodes[n.ID]; ok && s.Hand && s.Project == "" {
			s.Project = strings.ToLower(project[n.ID])
			l.Nodes[n.ID] = s
		}
	}
}

// placeNew gives each agent with no spot, and each agent whose project
// changed (dragged or not), a free cell next to its project's tiles, in the
// map's order, each taking its cell before the next.
func placeNew(l *Layout, m *Map, project map[string]string, now time.Time) {
	for _, n := range m.Nodes {
		own := strings.ToLower(project[n.ID])
		s, ok := l.Nodes[n.ID]
		if ok && s.Project == own {
			continue
		}
		delete(l.Nodes, n.ID)
		p := l.nearProject(n.ID, own)
		l.Nodes[n.ID] = Spot{X: p.X, Y: p.Y, At: now, Project: own}
	}
}

// One cell step on the map: a column across, a row down.
const (
	colStep = CellW // 144
	rowStep = CellH // 192
)

// nearProject is a free cell for id next to the tiles of its project (own,
// lower case; "" = the agents with no project): one cell step from any of
// them (colStep across, rowStep down), never above the project's top row,
// then the next ring out, up to 12. A dragged tile counts only when it sits
// within two cell steps of one placed automatically, so one dragged far
// away doesn't pull new agents after it. Among the cells of one ring: a
// column the project already uses first (it grows down), then the row
// nearest its top, then right of its first tile before left (as a cluster
// fills), the column nearest that tile, and left before right. With no tiles of its project, or no free cell in 12 rings, past
// the right end of the map.
func (l *Layout) nearProject(id, own string) Point {
	var auto, hand []Point
	for other, s := range l.Nodes {
		if other == id || s.Project != own {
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
			return math.Abs(a.X-h.X) <= 2*colStep && math.Abs(a.Y-h.Y) <= 2*rowStep
		}) {
			anchors = append(anchors, h)
		}
	}
	if len(anchors) == 0 {
		return snapPoint(l.freeEnd())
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
					q := snapPoint(Point{a.X + float64(dx)*colStep, a.Y + float64(dy)*rowStep})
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
			if ra, rb := a.X >= first, b.X >= first; ra != rb { // right of its first tile, as a cluster fills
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
			if l.free(id, q) {
				return q
			}
		}
	}
	return snapPoint(l.freeEnd())
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// tagRoom is the project tag's room above a tile.
const tagRoom = 26.0

// free says whether a tile for id at p, with its tag, keeps clear of every
// other saved spot's tile and tag, a cell's gap across and a quarter row
// down. Agents gone but not forgotten yet count too. Frames don't.
func (l *Layout) free(id string, p Point) bool {
	for other, s := range l.Nodes {
		if other == id {
			continue
		}
		if math.Abs(p.X-s.X) < CellW-0.5 && p.Y-tagRoom-(rowStep-tile)/4 < s.Y+tile && s.Y-tagRoom < p.Y+tile+(rowStep-tile)/4 {
			return false
		}
	}
	return true
}

// freeEnd is a spot past the right end of everything on the map, level with
// its top row.
func (l *Layout) freeEnd() Point {
	x1, y0 := math.Inf(-1), math.Inf(1)
	for _, s := range l.Nodes {
		x1, y0 = math.Max(x1, s.X+tile), math.Min(y0, s.Y)
	}
	if math.IsInf(x1, -1) {
		return Point{}
	}
	return Point{x1 + itemGap, y0}
}

// boxesMeet says whether tiles at a and b, each with its tag above, overlap.
func boxesMeet(a, b Point) bool {
	return math.Abs(a.X-b.X) < tile && a.Y-tagRoom < b.Y+tile && b.Y-tagRoom < a.Y+tile
}

// unstack moves the tiles nobody dragged off the others: dragged tiles never
// move (two that meet both stay), then the rest in the map's order; a tile
// on one already kept moves to the nearest free spot, searching outward a
// grid step at a time. It reports whether it moved any.
func unstack(l *Layout, m *Map, now time.Time) bool {
	order := make([]string, 0, len(m.Nodes))
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; ok {
			order = append(order, n.ID)
		}
	}
	slices.SortStableFunc(order, func(a, b string) int {
		ha, hb := l.Nodes[a].Hand, l.Nodes[b].Hand
		if ha == hb {
			return 0
		}
		if ha {
			return -1
		}
		return 1
	})
	var kept []Point
	moved := false
	for _, id := range order {
		s := l.Nodes[id]
		p := Point{s.X, s.Y}
		if !s.Hand && slices.ContainsFunc(kept, func(k Point) bool { return boxesMeet(p, k) }) {
			p = nearestFree(snapPoint(p), kept)
			l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now, Project: s.Project}
			moved = true
		}
		kept = append(kept, p)
	}
	return moved
}

// nearestFree is the free spot nearest p, on rings a grid step (24) apart
// around it.
func nearestFree(p Point, kept []Point) Point {
	free := func(q Point) bool {
		return !slices.ContainsFunc(kept, func(k Point) bool { return boxesMeet(q, k) })
	}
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
			if free(q) {
				return q
			}
		}
	}
	return p
}

// keepStamps gives each spot and frame that placing put back exactly where
// it was its old time, so a read that moves nothing changes nothing (and
// writes nothing).
func keepStamps(l, before *Layout) {
	for id, s := range l.Nodes {
		if o, ok := before.Nodes[id]; ok && o.X == s.X && o.Y == s.Y && o.Hand == s.Hand && o.Project == s.Project {
			l.Nodes[id] = o
		}
	}
	for k, f := range l.Groups {
		if o, ok := before.Groups[k]; ok && o.X == f.X && o.Y == f.Y && o.W == f.W && o.H == f.H && o.Hand == f.Hand && o.Project == f.Project {
			l.Groups[k] = o
		}
	}
}

// handKeep is how long the spot of a dragged tile outlasts its agent: one
// gone from the deck keeps it, for when it comes back, until it was last
// moved this long ago.
const handKeep = 30 * 24 * time.Hour

// prune forgets the spots of agents gone from the deck: at once for a tile
// nobody dragged, after handKeep for a dragged one. Only as the map opens.
func (l *Layout) prune(deck map[string]bool, now time.Time) {
	for id, s := range l.Nodes {
		if !deck[id] && (!s.Hand || now.Sub(s.At) > handKeep) {
			delete(l.Nodes, id)
		}
	}
}
