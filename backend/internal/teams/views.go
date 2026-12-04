package teams

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// map-views.json: where each agent and each project's frame sits on the map,
// per named view ("Desk", "Wall"), and the zoom and centre a view opens at.
// Dragging writes here and never to the team file. Every spot and frame
// carries the time it moved: when views are copied between machines, the
// latest move wins.

// Sizes on the map, in map units (a tile is 120 square).
const (
	CellW     = 144.0 // a node's cell: a tile and the gap around it (MAP-GOLD)
	CellH     = 192.0 // taller: the project tag above the tile, and 72 between a lead and its reports
	groupPad  = 24.0  // a frame's inner margin
	groupHead = 48.0  // room for the project's name at the top of a frame
	groupGap  = 64.0  // between frames
	MaxViews  = 20    // views kept
	MaxCoord  = 1e6   // positions stay within ±MaxCoord
	MaxZoom   = 8.0   // and the zoom between 1/MaxZoom and MaxZoom
	ViewsFile = "map-views.json"
)

// Layout is one view's saved positions.
type Layout struct {
	Zoom     float64          `json:"zoom"`
	Center   Point            `json:"center"`
	CenterAt time.Time        `json:"centerAt,omitzero"`  // when the zoom or centre last changed
	Nodes    map[string]Spot  `json:"nodes"`              // agent id -> where it sits
	Groups   map[string]Frame `json:"groups"`             // project name, lower case -> its frame
	Arranged int              `json:"arranged,omitempty"` // the arrangement (arrangeVersion) its automatic spots follow
	// Rearrange: a re-arrange button was pressed; the next Place, live or
	// not, arranges everything nobody moved by hand.
	Rearrange bool `json:"rearrange,omitempty"`
	// Repack: the agents dragged since the map was last placed. The next
	// Place, live or not, closes the gap each leaves in its team's block
	// (see repack).
	Repack []string `json:"repack,omitempty"`
}

// Spot is where one node sits, and when it got there.
type Spot struct {
	X    float64   `json:"x"`
	Y    float64   `json:"y"`
	At   time.Time `json:"at"`
	Hand bool      `json:"hand,omitempty"` // dragged there: arranging never moves it
	// Parent and Lead: the node's parent, and whether it led a team, when it
	// was placed. When either changes the spot goes, even one moved by hand,
	// and the tree is arranged again, so a lead always sits above its reports.
	// Tree says they were kept: spots from before this have none.
	Parent string `json:"parent,omitempty"`
	Lead   bool   `json:"lead,omitempty"`
	Tree   bool   `json:"tree,omitempty"`
	// Live: placed while the map was open (a new agent, or one linked to a
	// new lead), next to its lead, with nothing else moving. The next time
	// the map opens, it is arranged with the rest.
	Live bool `json:"live,omitempty"`
}

// Frame is a project group's rectangle, and when it last changed.
type Frame struct {
	Project string    `json:"project"` // the name as shown
	X       float64   `json:"x"`
	Y       float64   `json:"y"`
	W       float64   `json:"w"`
	H       float64   `json:"h"`
	At      time.Time `json:"at"`
	Hand    bool      `json:"hand,omitempty"` // moved or sized by hand: arranging never changes it
}

// viewsDoc is map-views.json.
type viewsDoc struct {
	Version int               `json:"version"`
	Views   map[string]Layout `json:"views"`
}

// Move is PUT /v1/map/views/{name}: only what moved.
type Move struct {
	Zoom   *float64             `json:"zoom,omitempty"`
	Center *Point               `json:"center,omitempty"`
	Nodes  map[string]Point     `json:"nodes,omitempty"`  // agent id -> new spot
	Groups map[string]GroupMove `json:"groups,omitempty"` // project name -> new frame
	// Arrange puts every node and frame nobody moved by hand back in the
	// automatic layout (on the next read of the map).
	Arrange bool `json:"arrange,omitempty"`
	// All, with Arrange, moves the tiles and frames moved by hand too: the
	// map's "Re-arrange all".
	All bool `json:"all,omitempty"`
	// Arranged is the arrangement the sender's map was showing (GET
	// /v1/map's view.arranged). Zoom and Center are kept only when it is the
	// current one, so a page left open from before an upgrade can't put its
	// old zoom back over the fitted view of the new arrangement.
	Arranged int `json:"arranged,omitempty"`
}

// GroupMove is a frame's new rectangle.
type GroupMove struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Check says what is wrong with a move, if anything.
func (m Move) Check() error {
	ok := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) <= MaxCoord }
	if m.Zoom != nil && !(*m.Zoom >= 1/MaxZoom && *m.Zoom <= MaxZoom) {
		return fmt.Errorf("zoom is %g to %g", 1/MaxZoom, MaxZoom)
	}
	if m.Center != nil && !(ok(m.Center.X) && ok(m.Center.Y)) {
		return errors.New("center is off the map")
	}
	if len(m.Nodes) > MaxAgents || len(m.Groups) > MaxAgents {
		return fmt.Errorf("at most %d nodes and %d groups at once", MaxAgents, MaxAgents)
	}
	for id, p := range m.Nodes {
		if !ValidID(id) {
			return fmt.Errorf("%q isn't an agent id", id)
		}
		if !ok(p.X) || !ok(p.Y) {
			return fmt.Errorf("%s is off the map", id)
		}
	}
	for name, g := range m.Groups {
		if name = strings.TrimSpace(name); name == "" || len(name) > 120 {
			return errors.New("a group needs its project's name (up to 120 characters)")
		}
		if !ok(g.X) || !ok(g.Y) || !(g.W > 0 && g.W <= MaxCoord) || !(g.H > 0 && g.H <= MaxCoord) {
			return fmt.Errorf("group %s is off the map", name)
		}
	}
	return nil
}

// Views keeps map-views.json: in memory, written on every change.
type Views struct {
	path string // "" = memory only (demo, tests)

	mu   sync.Mutex
	doc  viewsDoc
	subs map[chan struct{}]bool
}

// OpenViews reads the views file at path ("" = memory only). A missing file
// is no views; a broken one is reported and starts empty (it is written over
// on the next move).
func OpenViews(path string) (*Views, error) {
	v := &Views{path: path, doc: viewsDoc{Version: 1, Views: map[string]Layout{}}, subs: map[chan struct{}]bool{}}
	if path == "" {
		return v, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	var d viewsDoc
	if err := json.Unmarshal(b, &d); err != nil || d.Version != 1 {
		return v, fmt.Errorf("%s: not a views file (version 1)", path)
	}
	for name, l := range d.Views {
		v.doc.Views[name] = l.normal()
	}
	return v, nil
}

func (l Layout) normal() Layout {
	if l.Zoom == 0 {
		l.Zoom = 1
	}
	if l.Nodes == nil {
		l.Nodes = map[string]Spot{}
	}
	if l.Groups == nil {
		l.Groups = map[string]Frame{}
	}
	return l
}

func (l Layout) clone() Layout {
	c := l
	c.Nodes = make(map[string]Spot, len(l.Nodes))
	for k, s := range l.Nodes {
		c.Nodes[k] = s
	}
	c.Groups = make(map[string]Frame, len(l.Groups))
	for k, f := range l.Groups {
		c.Groups[k] = f
	}
	c.Repack = slices.Clone(l.Repack)
	return c
}

// Get is a copy of one view's layout (empty when it has none yet).
func (v *Views) Get(name string) Layout {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.doc.Views[name].normal().clone()
}

// Apply saves a move made at time at. A spot or frame that moved later
// already stays (the latest move wins).
func (v *Views) Apply(name string, m Move, at time.Time) error {
	if !ValidView(name) {
		return errors.New("a view's name is up to 40 letters, digits, spaces, dashes and underscores")
	}
	if err := m.Check(); err != nil {
		return err
	}
	at = at.UTC()
	v.mu.Lock()
	l, known := v.doc.Views[name]
	if !known && len(v.doc.Views) >= MaxViews {
		v.mu.Unlock()
		return fmt.Errorf("at most %d views", MaxViews)
	}
	l = l.normal().clone()
	if m.Arrange {
		// No migrate here: the next placing upgrades the view, with the
		// team file known (Book.Known), and checks its drags then.
		l.dropAuto()
		l.Rearrange = true
		if m.All {
			clear(l.Nodes)
			clear(l.Groups)
		}
	}
	if (m.Zoom != nil || m.Center != nil) && m.Arranged >= arrangeVersion && !at.Before(l.CenterAt) {
		if m.Zoom != nil {
			l.Zoom = *m.Zoom
		}
		if m.Center != nil {
			l.Center = *m.Center
		}
		l.CenterAt = at
	}
	// A drop goes on the grid; on another tile (or its tag), to the nearest
	// free cell instead.
	ids := slices.Sorted(maps.Keys(m.Nodes))
	for _, id := range ids {
		old, ok := l.Nodes[id]
		if ok && at.Before(old.At) {
			continue
		}
		p := snapPoint(m.Nodes[id])
		var others []Point
		for o, s := range l.Nodes {
			if _, moving := m.Nodes[o]; o != id && (!moving || o < id) {
				others = append(others, Point{s.X, s.Y})
			}
		}
		if slices.ContainsFunc(others, func(q Point) bool { return boxesMeet(p, q) }) {
			p = nearestFree(p, others, math.Inf(-1), math.Inf(1))
		}
		l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: at, Hand: true, Parent: old.Parent, Lead: old.Lead, Tree: old.Tree, Live: old.Live}
		if !slices.Contains(l.Repack, id) && len(l.Repack) < MaxAgents {
			l.Repack = append(l.Repack, id)
		}
	}
	for name, g := range m.Groups {
		name = strings.TrimSpace(name)
		k := strings.ToLower(name)
		if old, ok := l.Groups[k]; !ok || !at.Before(old.At) {
			l.Groups[k] = Frame{Project: name, X: g.X, Y: g.Y, W: g.W, H: g.H, At: at, Hand: true}
		}
	}
	if len(l.Nodes) > 4*MaxAgents {
		v.mu.Unlock()
		return fmt.Errorf("a view holds at most %d nodes", 4*MaxAgents)
	}
	return v.commit(name, l)
}

// commit stores l as view name, writes the file and tells subscribers.
// Called with mu held; it unlocks.
func (v *Views) commit(name string, l Layout) error {
	v.doc.Views[name] = l
	var err error
	if v.path != "" {
		var b []byte
		if b, err = json.MarshalIndent(v.doc, "", "  "); err == nil {
			if err = os.MkdirAll(filepath.Dir(v.path), 0o700); err == nil {
				err = writeFile(v.path, append(b, '\n'))
			}
		}
	}
	subs := make([]chan struct{}, 0, len(v.subs))
	for c := range v.subs {
		subs = append(subs, c)
	}
	v.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	return err
}

// Subscribe returns a channel that ticks when any view changes, and the
// function that stops it.
func (v *Views) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	v.mu.Lock()
	v.subs[c] = true
	v.mu.Unlock()
	return c, func() {
		v.mu.Lock()
		delete(v.subs, c)
		v.mu.Unlock()
	}
}

// Place gives every node of m a spot and every group a frame, from view
// name's layout, as the map opens (GET /v1/map?open=1): when a node or
// project is new, a node's parent changed or it became a lead, or a node
// was placed live, everything nobody moved by hand is arranged again (see
// arrange); spots and frames moved by hand never move. project maps an
// agent id to its project's name ("" = none).
func (v *Views) Place(name string, m *Map, project map[string]string, now time.Time) {
	v.place(name, m, project, now, false, true)
}

// PlaceLive places m while the map is open and someone may be watching
// (every read but the one that opens it, and event: map): nothing moves but
// the agents that have to. A new agent gets a free spot next to its lead;
// one linked to a new lead stays where it is if it already sits below it,
// else it moves to a free spot next to it. Every other spot stays exactly.
// Only a view never arranged, or one a re-arrange button asked for, is
// arranged in full.
func (v *Views) PlaceLive(name string, m *Map, project map[string]string, now time.Time) {
	v.place(name, m, project, now, true, true)
}

// Show places m as Place (open) or PlaceLive would, but saves nothing: the
// map while the team file isn't known yet (Book.Known). A view isn't
// upgraded to a new arrangement, nor its drags checked, on a tree that is
// flat only because the team file wasn't read.
func (v *Views) Show(name string, m *Map, project map[string]string, now time.Time, open bool) {
	v.place(name, m, project, now, !open, false)
}

func (v *Views) place(name string, m *Map, project map[string]string, now time.Time, live, save bool) {
	v.mu.Lock()
	l := v.doc.Views[name].normal().clone()
	var changed bool
	if live {
		changed = placeLive(&l, m, project, now.UTC())
	} else {
		changed = placeAll(&l, m, project, now.UTC())
	}
	if save && m.deck != nil {
		changed = l.prune(m) || changed
	}
	if !save || !changed || !ValidView(name) || len(v.doc.Views) >= MaxViews && v.doc.Views[name].Nodes == nil {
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

// placeAll adds what l is missing for m. When a node or project is new, or a
// node's parent changed or it became a lead since it was placed, everything
// nobody moved by hand is arranged again, so the tree stays a tree: the moved
// node's own spot goes even if it was moved by hand. It reports whether it
// changed l.
func placeAll(l *Layout, m *Map, project map[string]string, now time.Time) bool {
	old := l.Arranged
	migrated := l.migrate() // a view from an older arrangement: arrange it once
	missing := migrated || l.Rearrange
	// Upgrading to the grid: the drags made before go on it, and each is
	// checked once against the new layout (see dropBadHand).
	check := migrated && old >= 3 && old < gridVersion
	if check {
		dropTeamHand(l, m) // the team blocks change shape: they come back whole
		for id, s := range l.Nodes {
			if s.Hand {
				p := snapPoint(Point{s.X, s.Y})
				s.X, s.Y = p.X, p.Y
				l.Nodes[id] = s
			}
		}
	}
	if l.Rearrange {
		dropTeamHand(l, m) // Tidy up: every team block comes back whole
	}
	for _, n := range m.Nodes {
		if s, ok := l.Nodes[n.ID]; ok && s.Tree && (s.Parent != n.Parent || n.Role == RoleLead && !s.Lead) {
			delete(l.Nodes, n.ID)
			missing = true
		} else if ok && s.Live {
			missing = true
		}
	}
	for _, g := range m.Groups {
		if _, ok := l.Groups[strings.ToLower(g.Project)]; !ok {
			missing = true
		}
	}
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; !ok {
			missing = true
		}
	}
	if missing {
		// On the upgrade, a hand spot that lands on the new layout, or breaks
		// lead above report in it, goes too, and the rest is arranged again
		// without it. After that a drop holds wherever it is (only unstack
		// moves it).
		for range len(l.Nodes) + 1 {
			l.dropAuto()
			arrange(l, m, project, now)
			if !check || !dropBadHand(l, m) {
				break
			}
		}
		l.Rearrange = false
	}
	packed := repack(l, m, now)
	moved := unstack(l, m, now, false)
	return stampTree(l, m) || missing || moved || packed
}

// gridVersion is the arrangement that put the map on the grid, as MAP-GOLD.
// The drags made before it are checked once on the upgrade (dropBadHand).
const gridVersion = 10

// dropTeamHand forgets the hand spots of team blocks (Tidy up): each lead
// with reports, other than the top agent, and its reports, so the block
// comes back whole, a report dragged out of it included.
func dropTeamHand(l *Layout, m *Map) {
	kids, parent := treeOf(m)
	for id, ks := range kids {
		if parent[id] == "" {
			continue // the top agent: its own reports are no team
		}
		delete(l.Nodes, id)
		for _, k := range ks {
			delete(l.Nodes, k)
		}
	}
}

// dropBadHand forgets the hand spots of m's nodes that don't fit the new
// layout after an upgrade: one
// not below its parent or not above each of its reports, one on another
// tile (of two hand spots on each other, the older goes), one inside the
// box of a team block it isn't part of (from under the lead to its last
// row: the map routes a block's lines only when nothing else is in it). It
// reports whether it dropped any.
func dropBadHand(l *Layout, m *Map) bool {
	bad := map[string]bool{}
	kids, _ := treeOf(m)
	for lead, ks := range kids {
		ls, ok := l.Nodes[lead]
		if !ok || len(ks) < 2 {
			continue
		}
		x0, x1, y1 := math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, k := range ks {
			if s, ok := l.Nodes[k]; ok {
				x0, x1, y1 = math.Min(x0, s.X), math.Max(x1, s.X+tile), math.Max(y1, s.Y+tile)
			}
		}
		in := map[string]bool{lead: true}
		for _, k := range ks {
			in[k] = true
		}
		for _, n := range m.Nodes {
			if s, ok := l.Nodes[n.ID]; ok && s.Hand && !in[n.ID] && s.X < x1 && s.X+tile > x0 && s.Y < y1 && s.Y+tile > ls.Y+tile {
				bad[n.ID] = true
			}
		}
	}
	for _, n := range m.Nodes {
		s, ok := l.Nodes[n.ID]
		if !ok || !s.Hand {
			continue
		}
		if p, ok := l.Nodes[n.Parent]; ok && n.Parent != n.ID && s.Y <= p.Y {
			bad[n.ID] = true
		}
		for _, o := range m.Nodes {
			c, ok := l.Nodes[o.ID]
			if !ok || o.ID == n.ID {
				continue
			}
			if o.Parent == n.ID && c.Y <= s.Y {
				bad[n.ID] = true
			}
			if boxesMeet(Point{s.X, s.Y}, Point{c.X, c.Y}) && (!c.Hand || s.At.Before(c.At) || s.At.Equal(c.At) && n.ID > o.ID) {
				bad[n.ID] = true
			}
		}
	}
	for id := range bad {
		delete(l.Nodes, id)
	}
	return len(bad) > 0
}

// boxesMeet says whether tiles at a and b, each with its tag above, overlap.
func boxesMeet(a, b Point) bool {
	return math.Abs(a.X-b.X) < tile && a.Y-tagRoom < b.Y+tile && b.Y-tagRoom < a.Y+tile
}

// unstack makes sure no two of m's tiles overlap, whatever the saved spots:
// hand spots stay first (the latest moved first), then the rest in the
// map's order; a tile on one already kept moves to the nearest free spot,
// searching outward a grid step (24) at a time, below its lead and above
// its reports when such a spot is near. A moved spot is no longer a hand
// spot; live, it is marked Live, so the next open arranges it. It reports
// whether it moved any.
func unstack(l *Layout, m *Map, now time.Time, live bool) bool {
	order := make([]string, 0, len(m.Nodes))
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; ok {
			order = append(order, n.ID)
		}
	}
	rank := func(id string) int {
		if l.Nodes[id].Hand {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(order, func(a, b string) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 || rank(a) == 1 {
			return c
		}
		return l.Nodes[b].At.Compare(l.Nodes[a].At) // the latest drag first
	})
	parent := map[string]string{}
	for _, n := range m.Nodes {
		parent[n.ID] = n.Parent
	}
	var kept []Point
	moved := false
	for _, id := range order {
		s := l.Nodes[id]
		p := Point{s.X, s.Y}
		if slices.ContainsFunc(kept, func(k Point) bool { return boxesMeet(p, k) }) {
			lo, hi := math.Inf(-1), math.Inf(1) // the rows it may take: below its lead, above its reports
			if ps, ok := l.Nodes[parent[id]]; ok && parent[id] != id {
				lo = ps.Y
			}
			for c, pc := range parent {
				if cs, ok := l.Nodes[c]; ok && pc == id && c != id {
					hi = math.Min(hi, cs.Y)
				}
			}
			p = nearestFree(snapPoint(p), kept, lo, hi)
			l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now, Parent: s.Parent, Lead: s.Lead, Tree: s.Tree, Live: live || s.Live}
			moved = true
		}
		kept = append(kept, p)
	}
	return moved
}

// nearestFree is the free spot nearest p, on rings a grid step (24) apart
// around it: one between rows lo and hi if there is one within 40 steps,
// else any.
func nearestFree(p Point, kept []Point, lo, hi float64) Point {
	free := func(q Point) bool {
		return !slices.ContainsFunc(kept, func(k Point) bool { return boxesMeet(q, k) })
	}
	const step = 24.0
	for r := 1; r <= 400; r++ {
		var ring []Point
		for i := -r; i <= r; i++ {
			ring = append(ring, Point{p.X + float64(i)*step, p.Y - float64(r)*step}, Point{p.X + float64(i)*step, p.Y + float64(r)*step})
			if i > -r && i < r {
				ring = append(ring, Point{p.X - float64(r)*step, p.Y + float64(i)*step}, Point{p.X + float64(r)*step, p.Y + float64(i)*step})
			}
		}
		slices.SortStableFunc(ring, func(a, b Point) int {
			return cmp.Compare(math.Hypot(a.X-p.X, a.Y-p.Y), math.Hypot(b.X-p.X, b.Y-p.Y))
		})
		for _, q := range ring {
			if free(q) && (r > 40 || q.Y > lo && q.Y < hi) {
				return q
			}
		}
	}
	return p
}

// placeLive adds what l is missing for m without moving anything else (see
// PlaceLive). It keeps the tree stamps as they were, so the next open sees
// what changed. It reports whether it changed l.
func placeLive(l *Layout, m *Map, project map[string]string, now time.Time) bool {
	if l.Arranged < arrangeVersion || l.Rearrange || len(l.Nodes) == 0 {
		return placeAll(l, m, project, now) // it migrates the view
	}
	kids, parent := treeOf(m)
	project = leadsJoin(project, kids, parent)
	// Linked to a new lead and not below it: off its spot, to be placed again.
	for _, n := range m.Nodes {
		s, ok := l.Nodes[n.ID]
		p, pok := l.Nodes[parent[n.ID]]
		if ok && s.Tree && s.Parent != n.Parent && pok && s.Y <= p.Y {
			delete(l.Nodes, n.ID)
		}
	}
	// Every agent with no spot, once its lead has one: next to it. One whose
	// lead isn't on the map (or whose leads loop) goes at the map's end.
	var moved []string
	put := func(id string, at Point) {
		at = snapPoint(at)
		l.Nodes[id] = Spot{X: at.X, Y: at.Y, At: now, Live: true}
		moved = append(moved, id)
	}
	for progress := true; progress; {
		progress = false
		for _, n := range m.Nodes {
			if _, ok := l.Nodes[n.ID]; ok {
				continue
			}
			if p, ok := l.Nodes[parent[n.ID]]; ok {
				put(n.ID, l.freeNear(n.ID, Point{p.X, p.Y}, kids[parent[n.ID]], m, project))
				progress = true
			} else if parent[n.ID] == "" {
				put(n.ID, l.freeEnd())
				progress = true
			}
		}
	}
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; !ok {
			put(n.ID, l.freeEnd())
		}
	}
	// The frames of the projects that gained an agent, and of any new project.
	touched := map[string]bool{}
	for _, id := range moved {
		touched[strings.ToLower(project[id])] = true
	}
	for _, g := range m.Groups {
		k := strings.ToLower(g.Project)
		if _, ok := l.Groups[k]; !ok {
			touched[k] = true
		}
	}
	frames(l, m, project, touched, now)
	packed := repack(l, m, now)
	unstacked := unstack(l, m, now, true)
	return len(moved) > 0 || unstacked || packed
}

// repack closes the gap each agent dragged since the last placing
// (l.Repack) leaves in its team's block, as MAP-GOLD-drag frame 4: the
// block's other reports are laid out again under its lead, which stays,
// so they fill the emptied slot (a lone last report moves up, or centres)
// and the block keeps its shape; the dragged one's pipe keeps its lane down
// the channel. Nothing outside that block moves. It reports whether any
// spot moved, or l.Repack was cleared.
func repack(l *Layout, m *Map, now time.Time) bool {
	if len(l.Repack) == 0 {
		return false
	}
	ids := l.Repack
	l.Repack = nil
	kids, parent := treeOf(m)
	root := ""
	for _, n := range m.Nodes {
		if n.Parent == "" && n.Role == RoleLead && (root == "" || len(kids[n.ID]) > len(kids[root])) {
			root = n.ID
		}
	}
	// The team each one left: the lead under the top agent (or under no
	// one) its line goes up to. A team's lead dragged itself leaves no gap.
	leads := map[string]bool{}
	for _, id := range ids {
		lead, seen := id, map[string]bool{}
		for parent[lead] != "" && parent[lead] != root && !seen[lead] {
			seen[lead] = true
			lead = parent[lead]
		}
		if lead != id && lead != root {
			leads[lead] = true
		}
	}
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
	for _, lead := range slices.Sorted(maps.Keys(leads)) {
		at, ok := l.Nodes[lead]
		if !ok {
			continue
		}
		b := f.tree(lead)
		dx := at.X - b.lead
		for _, c := range b.cells {
			if c.id == lead {
				continue
			}
			s, ok := l.Nodes[c.id]
			if p := snapPoint(Point{dx + c.x, at.Y + c.y}); !ok || s.X != p.X || s.Y != p.Y {
				s.X, s.Y, s.At = p.X, p.Y, now
				l.Nodes[c.id] = s
			}
		}
	}
	return true
}

// prune forgets the spots of agents that are gone: neither on the deck
// (m.deck) nor named in the team file. One the team file still names keeps
// its spot, for when it comes back.
func (l *Layout) prune(m *Map) bool {
	gone := false
	for id := range l.Nodes {
		if !m.deck[id] && !m.named[id] {
			delete(l.Nodes, id)
			gone = true
		}
	}
	return gone
}

// stampTree keeps each spot's parent and lead as they are now (see Spot). It
// reports whether any changed.
func stampTree(l *Layout, m *Map) bool {
	changed := false
	for _, n := range m.Nodes {
		if s, ok := l.Nodes[n.ID]; ok && (!s.Tree || s.Parent != n.Parent || s.Lead != (n.Role == RoleLead)) {
			s.Parent, s.Lead, s.Tree = n.Parent, n.Role == RoleLead, true
			l.Nodes[n.ID] = s
			changed = true
		}
	}
	return changed
}

// treeOf is each node's children on the map, and each node's parent there.
func treeOf(m *Map) (map[string][]string, map[string]string) {
	in := map[string]bool{}
	for _, n := range m.Nodes {
		in[n.ID] = true
	}
	kids, parent := map[string][]string{}, map[string]string{}
	for _, n := range m.Nodes {
		if n.Parent != "" && in[n.Parent] && n.Parent != n.ID {
			kids[n.Parent] = append(kids[n.Parent], n.ID)
			parent[n.ID] = n.Parent
		}
	}
	return kids, parent
}

// freeNear is a free spot for id below its lead at lead: in the lead's
// block (a column or row its other reports use), else the nearest one under
// it, covering no tile or tag and no other project's frame. The nearest row
// first, then the nearest to the lead's column.
func (l *Layout) freeNear(id string, lead Point, kids []string, m *Map, project map[string]string) Point {
	xs := map[float64]bool{}
	ys := map[float64]bool{}
	for k := -12; k <= 12; k++ {
		xs[lead.X+float64(k)*(tile+teamColGap)] = true
	}
	for r := 1; r <= 24; r++ {
		ys[lead.Y+float64(r)*(tile+teamRowGap)] = true
	}
	for _, k := range kids {
		if s, ok := l.Nodes[k]; ok && k != id {
			xs[s.X], ys[s.Y] = true, true
			xs[s.X-tile-teamColGap], xs[s.X+tile+teamColGap] = true, true
			ys[s.Y+tile+teamRowGap] = true
		}
	}
	var cands []Point
	for y := range ys {
		if y <= lead.Y {
			continue
		}
		for x := range xs {
			cands = append(cands, Point{x, y})
		}
	}
	slices.SortFunc(cands, func(a, b Point) int {
		if a.Y != b.Y {
			return cmp.Compare(a.Y, b.Y)
		}
		if da, db := math.Abs(a.X-lead.X), math.Abs(b.X-lead.X); da != db {
			return cmp.Compare(da, db)
		}
		return cmp.Compare(a.X, b.X)
	})
	own := strings.ToLower(project[id])
	for _, c := range cands {
		if l.free(id, c, own) {
			return c
		}
	}
	return l.freeEnd()
}

// free says whether a tile for id at p, with its tag, keeps clear of every
// other tile and tag (a cell's gap across, room for a channel down) and of
// the frames of projects other than own.
func (l *Layout) free(id string, p Point, own string) bool {
	for other, s := range l.Nodes {
		if other == id {
			continue
		}
		if math.Abs(p.X-s.X) < CellW-0.5 && p.Y-tagRoom-teamRowGap/4 < s.Y+tile && s.Y-tagRoom < p.Y+tile+teamRowGap/4 {
			return false
		}
	}
	for k, f := range l.Groups {
		if k != own && p.X < f.X+f.W && f.X < p.X+tile && p.Y-tagRoom < f.Y+f.H && f.Y < p.Y+tile {
			return false
		}
	}
	return true
}

// freeEnd is a spot past the right end of everything on the map, level
// with its top row of agents under the top one.
func (l *Layout) freeEnd() Point {
	x1, ys := math.Inf(-1), []float64{}
	for _, s := range l.Nodes {
		x1 = math.Max(x1, s.X+tile)
		ys = append(ys, s.Y)
	}
	for _, f := range l.Groups {
		x1 = math.Max(x1, f.X+f.W)
	}
	if math.IsInf(x1, -1) {
		return Point{}
	}
	slices.Sort(ys)
	y := ys[0]
	for _, v := range ys {
		if v > y {
			y = v // the second row: under the top agent
			break
		}
	}
	return Point{x1 + itemGap, y}
}
