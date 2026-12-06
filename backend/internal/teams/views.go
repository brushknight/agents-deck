package teams

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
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
	CellW     = 144.0 // a node's cell: a tile and the gap around it (the design)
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
	// Fixed: the one-time fix (fixVersion) the view has had (fixOnce).
	Fixed int `json:"fixed,omitempty"`
}

// Spot is where one node sits, and when it got there.
type Spot struct {
	X    float64   `json:"x"`
	Y    float64   `json:"y"`
	At   time.Time `json:"at"`
	Hand bool      `json:"hand,omitempty"` // dragged there: arranging never moves it
	// Parent and Lead (the stamp): the manager the tile was placed next to,
	// and whether it led a team then. When the team file gives the agent
	// another manager, a tile nobody moved goes next to the new one, once; a
	// tile moved by hand stays and only its stamp changes (placeNew).
	// Becoming a lead moves nothing. Tree says the stamp was kept: spots
	// from older builds have none until the one-time fix (fixOnce).
	Parent string `json:"parent,omitempty"`
	Lead   bool   `json:"lead,omitempty"`
	Tree   bool   `json:"tree,omitempty"`
	// Live: older builds marked a tile placed while the map was open, to be
	// arranged on the next open. Nothing reads it now; the one-time fix
	// clears it.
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
		// team file known (Book.Known).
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
		// Not Live: a drag never makes a later open arrange the map. Only
		// the dropped tile moves; a gap it leaves stays until Tidy up.
		l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: at, Hand: true, Parent: old.Parent, Lead: old.Lead, Tree: old.Tree}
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
// name's layout, as the map opens (GET /v1/map?open=1). It lays the map out
// only when the view was never arranged, comes from an older arrangement, or
// a re-arrange button asked for it (see placeAll). Otherwise it is a live
// read (PlaceLive) that may also make the one-time fix (fixOnce) and forget
// the spots of agents that are gone (prune). project maps an agent id to its
// project's name ("" = none).
func (v *Views) Place(name string, m *Map, project map[string]string, now time.Time) {
	v.place(name, m, project, now, false, true)
}

// PlaceLive places m while the map is open and someone may be watching
// (every read but the one that opens it, and event: map): nothing moves but
// the agents that have to (see placeNew). A new agent gets a free cell next
// to its manager's other reports; an agent the team file gives a new
// manager moves next to it once, unless it was moved by hand. Every other
// spot stays exactly.
func (v *Views) PlaceLive(name string, m *Map, project map[string]string, now time.Time) {
	v.place(name, m, project, now, true, true)
}

// Show places m as Place (open) or PlaceLive would, but saves nothing: the
// map while the team file isn't known yet (Book.Known). Nothing is placed,
// stamped or upgraded for good on a tree that is flat only because the team
// file wasn't read.
func (v *Views) Show(name string, m *Map, project map[string]string, now time.Time, open bool) {
	v.place(name, m, project, now, !open, false)
}

// place holds the views' lock from reading the layout to saving it, so two
// reads at once never pick the same free cell.
func (v *Views) place(name string, m *Map, project map[string]string, now time.Time, live, save bool) {
	now = now.UTC()
	v.mu.Lock()
	was := v.doc.Views[name].normal()
	l := was.clone()
	fixed := false
	if l.Arranged < arrangeVersion || l.Rearrange || len(l.Nodes) == 0 {
		placeAll(&l, m, project, now)
	} else {
		// The one-time fix: only as the map opens, with the team file known
		// and the deck's full agent list (m.deck, see Map.OnDeck).
		if save && !live && m.deck != nil && l.Fixed < fixVersion {
			fixOnce(&l, m, project, now, name)
			fixed = true
		}
		placeNew(&l, m, project, now)
	}
	if save && !live && m.deck != nil {
		l.prune(m, now)
	}
	// Saved only when something changed: a read that places every tile
	// where it was writes nothing.
	changed := !reflect.DeepEqual(was, l)
	if !save || !changed || !ValidView(name) || len(v.doc.Views) >= MaxViews && v.doc.Views[name].Nodes == nil {
		v.mu.Unlock()
	} else if err := v.commit(name, l); err != nil && fixed {
		// The fix counts only once it is saved: the next open makes it again.
		v.mu.Lock()
		v.doc.Views[name] = was
		v.mu.Unlock()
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

// placeAll lays out everything nobody moved by hand: for a view never
// arranged, one from an older arrangement (once), and after Tidy up or
// Re-arrange all (Layout.Rearrange). Tiles moved by hand stay; Tidy up
// drops only the hand spots of team blocks, so each comes back whole.
// Every spot is stamped, so the view needs no one-time fix.
func placeAll(l *Layout, m *Map, project map[string]string, now time.Time) {
	before := l.clone()
	old := l.Arranged
	migrated := l.migrate() // a view from an older arrangement: arrange it once
	// Upgrading to the grid: the drags made before go on it (Tidy up lays
	// the rest out again).
	if migrated && old >= 3 && old < gridVersion {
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
	l.dropAuto()
	arrange(l, m, project, now)
	l.Rearrange = false
	unstack(l, m, now)
	keepStamps(l, &before)
	clearLive(l)
	stampTree(l, m)
	l.Fixed = fixVersion
}

// clearLive takes off the live marks older builds kept (Spot.Live).
func clearLive(l *Layout) {
	for id, s := range l.Nodes {
		if s.Live {
			s.Live = false
			l.Nodes[id] = s
		}
	}
}

// keepStamps gives each spot and frame that arranging put back exactly where
// it was its old time and stamps, so arranging moves nothing it needn't.
func keepStamps(l, before *Layout) {
	for id, s := range l.Nodes {
		if o, ok := before.Nodes[id]; ok && o.X == s.X && o.Y == s.Y && o.Hand == s.Hand {
			l.Nodes[id] = o
		}
	}
	for k, f := range l.Groups {
		if o, ok := before.Groups[k]; ok && o.X == f.X && o.Y == f.Y && o.W == f.W && o.H == f.H && o.Hand == f.Hand && o.Project == f.Project {
			l.Groups[k] = o
		}
	}
}

// fixVersion is the one-time fix a view has had (Layout.Fixed, see fixOnce).
const fixVersion = 1

// block is the block of manager mgr for the tile of id: the manager, the
// cell under it, and the reports among kids (id left out) nobody moved by
// hand that auto accepts; then the reports moved by hand within two cell
// steps of those, so one dragged far away doesn't stretch it. It returns
// the reports in it and the box around it all (top left, bottom right).
func (l *Layout) block(id, mgr string, kids []string, auto func(Spot) bool) (in []Point, x0, y0, x1, y1 float64) {
	ms := l.Nodes[mgr]
	x0, y0, x1, y1 = ms.X, ms.Y, ms.X, ms.Y+rowStep
	for _, k := range kids {
		if s, ok := l.Nodes[k]; ok && k != id && !s.Hand && auto(s) {
			in = append(in, Point{s.X, s.Y})
			x0, y0, x1, y1 = math.Min(x0, s.X), math.Min(y0, s.Y), math.Max(x1, s.X), math.Max(y1, s.Y)
		}
	}
	ax0, ay0, ax1, ay1 := x0, y0, x1, y1
	for _, k := range kids {
		s, ok := l.Nodes[k]
		if !ok || k == id || !s.Hand || s.X < ax0-2*colStep || s.X > ax1+2*colStep || s.Y < ay0-2*rowStep || s.Y > ay1+2*rowStep {
			continue
		}
		in = append(in, Point{s.X, s.Y})
		x0, y0, x1, y1 = math.Min(x0, s.X), math.Min(y0, s.Y), math.Max(x1, s.X), math.Max(y1, s.Y)
	}
	return in, x0, y0, x1, y1
}

// stray says whether the tile of id, at s, is out of place next to its
// manager mgr: above or level with the manager (where nearManager never
// puts a report), or more than one cell step outside its block (block,
// counting the automatic reports stamped with this manager: those stay).
func (l *Layout) stray(id string, s Spot, mgr string, kids []string) bool {
	_, x0, y0, x1, y1 := l.block(id, mgr, kids, func(k Spot) bool { return k.Tree && k.Parent == mgr })
	return s.Y < l.Nodes[mgr].Y+rowStep || s.X < x0-colStep || s.X > x1+colStep || s.Y < y0-rowStep || s.Y > y1+rowStep
}

// fixOnce puts back, once, the tiles that older builds left far from their
// manager: an automatic tile (never moved by hand) whose stamp is missing or
// names another parent, and that strays from its manager's block (stray,
// measured before anything moves). Each goes next to its manager's other
// reports (see nearManager), in id order, each taking its cell before the
// next. A tile whose manager isn't on the map stays (placeNew looks at it
// again when the manager shows up). Then tiles nobody moved by hand that
// overlap another move off it (unstack), every spot is stamped (Spot) and
// the old live marks go. It logs one line per tile it puts back.
func fixOnce(l *Layout, m *Map, project map[string]string, now time.Time, view string) {
	kids, parent := treeOf(m)
	var moving []string
	for _, n := range m.Nodes {
		s, ok := l.Nodes[n.ID]
		mgr := parent[n.ID]
		if _, mok := l.Nodes[mgr]; !ok || s.Hand || !mok || s.Tree && s.Parent == n.Parent {
			continue
		}
		if l.stray(n.ID, s, mgr, kids[mgr]) {
			moving = append(moving, n.ID)
		}
	}
	sort.Strings(moving)
	old := map[string]Spot{}
	for _, id := range moving {
		old[id] = l.Nodes[id]
		delete(l.Nodes, id)
	}
	touched := map[string]bool{}
	for _, id := range moving {
		p := l.nearManager(id, parent[id], kids[parent[id]])
		l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now}
		touched[strings.ToLower(project[id])] = true
		log.Printf("map %s: %s moved next to its manager, from (%g, %g) to (%g, %g)", view, id, old[id].X, old[id].Y, p.X, p.Y)
	}
	unstack(l, m, now)
	clearLive(l)
	for _, n := range m.Nodes {
		if s, ok := l.Nodes[n.ID]; ok && (s.Hand || parent[n.ID] != "" || n.Parent == "") {
			s.Parent, s.Lead, s.Tree = n.Parent, n.Role == RoleLead, true // the backfill
			l.Nodes[n.ID] = s
		}
	}
	l.Fixed = fixVersion
	frames(l, m, leadsJoin(project, kids, parent), touched, now)
}

// placeNew gives a spot to every node of m that has none, next to its
// manager's other reports (nearManager), and stamps it (Spot.Parent). Once
// the view has had the one-time fix, it also follows the team file: a tile
// whose manager changed is placed again next to the new one, when that one
// is on the map and named in the team file and the tile strays from its
// block or sits above its manager's first row (stray); one within one cell
// step of the block, or moved by hand, only
// gets the new stamp. An old tile with no stamp whose manager
// wasn't on the map at the fix gets the fix's rule when the manager shows
// up: put back next to it if it strays, else only stamped. Nothing else
// moves: a lead's reports stay where they are, tiles that overlap stay, and
// an agent that leaves leaves a gap.
func placeNew(l *Layout, m *Map, project map[string]string, now time.Time) {
	kids, parent := treeOf(m)
	stamp := func(id string, s Spot, p string, lead bool) {
		s.Parent, s.Lead, s.Tree = p, lead, true
		l.Nodes[id] = s
	}
	if l.Fixed >= fixVersion {
		for _, n := range m.Nodes {
			s, ok := l.Nodes[n.ID]
			if !ok || s.Tree && s.Parent == n.Parent {
				continue
			}
			_, mgrOn := l.Nodes[parent[n.ID]]
			mgrOn = mgrOn && parent[n.ID] != ""
			switch {
			case !s.Tree && (s.Hand || n.Parent == ""):
				stamp(n.ID, s, n.Parent, n.Role == RoleLead) // a stamp it never had
			case !s.Tree:
				// below, once its manager has a spot
			case s.Hand:
				stamp(n.ID, s, n.Parent, n.Role == RoleLead) // its line goes to it
			case mgrOn && !n.DefaultParent && l.stray(n.ID, s, parent[n.ID], kids[parent[n.ID]]):
				delete(l.Nodes, n.ID) // placed again below, next to its new manager
			case mgrOn && !n.DefaultParent:
				stamp(n.ID, s, n.Parent, n.Role == RoleLead) // already by its new manager's block
			}
		}
	}
	project = leadsJoin(project, kids, parent)
	touched := map[string]bool{}
	put := func(id, by string, p Point, lead bool) {
		l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now, Parent: by, Lead: lead, Tree: true}
		touched[strings.ToLower(project[id])] = true
	}
	// A manager first, then its reports. One whose manager isn't on the
	// map goes with the top agent's reports, stamped so (it moves once,
	// when its manager shows up); one with no manager, at the map's end.
	for progress := true; progress; {
		progress = false
		for _, n := range m.Nodes {
			if _, ok := l.Nodes[n.ID]; ok {
				continue
			}
			lead := n.Role == RoleLead
			_, mok := l.Nodes[n.Parent]
			_, rok := l.Nodes[m.root]
			switch {
			case parent[n.ID] != "" && mok:
				put(n.ID, n.Parent, l.nearManager(n.ID, n.Parent, kids[n.Parent]), lead)
			case parent[n.ID] != "":
				continue // its manager gets a spot first
			case n.Parent != "" && rok && m.root != n.ID:
				put(n.ID, m.root, l.nearManager(n.ID, m.root, kids[m.root]), lead)
			default:
				put(n.ID, n.Parent, snapPoint(l.freeEnd()), lead)
			}
			progress = true
		}
	}
	for _, n := range m.Nodes {
		if _, ok := l.Nodes[n.ID]; !ok {
			put(n.ID, n.Parent, snapPoint(l.freeEnd()), n.Role == RoleLead) // leads that loop
		}
	}
	// An old tile with no stamp, nobody moved, whose manager is on the map
	// now: the one-time fix's rule.
	if l.Fixed >= fixVersion {
		for _, n := range m.Nodes {
			s, ok := l.Nodes[n.ID]
			mgr := parent[n.ID]
			if _, mok := l.Nodes[mgr]; !ok || s.Tree || s.Hand || !mok {
				continue
			}
			if l.stray(n.ID, s, mgr, kids[mgr]) {
				delete(l.Nodes, n.ID)
				put(n.ID, mgr, l.nearManager(n.ID, mgr, kids[mgr]), n.Role == RoleLead)
			} else {
				stamp(n.ID, s, n.Parent, n.Role == RoleLead)
			}
		}
	}
	for _, g := range m.Groups {
		k := strings.ToLower(g.Project)
		if _, ok := l.Groups[k]; !ok {
			touched[k] = true
		}
	}
	if len(touched) > 0 {
		frames(l, m, project, touched, now)
	}
}

// One cell step on the map: a column of a team block across (a tile and the
// gap between two columns), a row down.
const (
	colStep = tile + teamColGap // 168
	rowStep = tile + teamRowGap // 192
)

// Ties among free cells at the same distance from a manager's reports
// (nearManager). Option A: a column the block already uses first, so the
// block grows down. Option B: a row it already uses first, so it grows
// across. Pick one here.
var tieRule = tieColumnsFirst

const (
	tieColumnsFirst = iota // A
	tieRowsFirst           // B
)

// nearManager is a free cell for id next to the other reports of its
// manager mgr: one cell step (colStep across, rowStep down) from any of them,
// never above the manager's first row, then the next ring out, up to 12;
// with no other reports, right under the manager first. The reports are
// those of its block (block): one moved by hand counts only near the
// others, so one dragged far away doesn't pull new agents after it. Among cells of one
// ring, tieRule decides, then the row nearest the manager, the column
// nearest it, and left before right. A cell is free when its tile and tag
// clear every saved spot (agents gone but not yet forgotten too). Past 12
// rings, the map's end.
func (l *Layout) nearManager(id, mgr string, kids []string) Point {
	ms := l.Nodes[mgr]
	anchors, _, _, _, _ := l.block(id, mgr, kids, func(Spot) bool { return true })
	cols, rows := map[float64]bool{}, map[float64]bool{}
	for _, a := range anchors {
		cols[a.X], rows[a.Y] = true, true
	}
	first := 1
	if len(anchors) == 0 {
		anchors, first = []Point{{ms.X, ms.Y + rowStep}}, 0
	}
	key := func(q Point) [2]bool {
		if tieRule == tieRowsFirst {
			return [2]bool{!rows[q.Y], !cols[q.X]}
		}
		return [2]bool{!cols[q.X], !rows[q.Y]}
	}
	less := func(a, b bool) int {
		if a == b {
			return 0
		}
		if !a {
			return -1
		}
		return 1
	}
	for r := first; r <= 12; r++ {
		seen := map[Point]bool{}
		var cells []Point
		for _, a := range anchors {
			for dx := -r; dx <= r; dx++ {
				for dy := -r; dy <= r; dy++ {
					q := snapPoint(Point{a.X + float64(dx)*colStep, a.Y + float64(dy)*rowStep})
					if max(abs(dx), abs(dy)) == r && q.Y >= ms.Y+rowStep && !seen[q] {
						seen[q] = true
						cells = append(cells, q)
					}
				}
			}
		}
		slices.SortFunc(cells, func(a, b Point) int {
			ka, kb := key(a), key(b)
			if c := less(ka[0], kb[0]); c != 0 {
				return c
			}
			if c := less(ka[1], kb[1]); c != 0 {
				return c
			}
			if a.Y != b.Y {
				return cmp.Compare(a.Y, b.Y)
			}
			if da, db := math.Abs(a.X-ms.X), math.Abs(b.X-ms.X); da != db {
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

// gridVersion is the arrangement that put the map on the grid, as the design.
// The drags made before it go onto the grid on the upgrade.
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

// boxesMeet says whether tiles at a and b, each with its tag above, overlap.
func boxesMeet(a, b Point) bool {
	return math.Abs(a.X-b.X) < tile && a.Y-tagRoom < b.Y+tile && b.Y-tagRoom < a.Y+tile
}

// unstack moves the tiles nobody moved by hand off the others, whatever the
// saved spots: hand spots never move (two that meet both stay), then the
// rest in the map's order; a tile on one already kept moves to the nearest
// free spot, searching outward a grid step (24) at a time, below its lead
// and above its reports when such a spot is near. It reports whether it
// moved any.
func unstack(l *Layout, m *Map, now time.Time) bool {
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
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
	parent := map[string]string{}
	for _, n := range m.Nodes {
		parent[n.ID] = n.Parent
	}
	var kept []Point
	moved := false
	for _, id := range order {
		s := l.Nodes[id]
		p := Point{s.X, s.Y}
		if !s.Hand && slices.ContainsFunc(kept, func(k Point) bool { return boxesMeet(p, k) }) {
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
			l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: now, Parent: s.Parent, Lead: s.Lead, Tree: s.Tree}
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

// handKeep is how long the spot of a tile moved by hand outlasts its agent:
// one gone from the deck and the team file keeps it, for when it comes
// back, until it was last moved this long ago.
const handKeep = 30 * 24 * time.Hour

// prune forgets the spots of agents that are gone: neither on the deck
// (m.deck) nor named in the team file. One the team file still names keeps
// its spot, for when it comes back, and so does one moved by hand in the
// last 30 days (handKeep). Only as the map opens (Place), never on a live
// read.
func (l *Layout) prune(m *Map, now time.Time) bool {
	gone := false
	for id, s := range l.Nodes {
		if !m.deck[id] && !m.named[id] && (!s.Hand || now.Sub(s.At) > handKeep) {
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

// free says whether a tile for id at p, with its tag, keeps clear of every
// other saved spot's tile and tag (a cell's gap across, room for a channel
// down). Frames don't count: the map doesn't draw them.
func (l *Layout) free(id string, p Point) bool {
	for other, s := range l.Nodes {
		if other == id {
			continue
		}
		if math.Abs(p.X-s.X) < CellW-0.5 && p.Y-tagRoom-teamRowGap/4 < s.Y+tile && s.Y-tagRoom < p.Y+tile+teamRowGap/4 {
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
