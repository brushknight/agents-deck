package teams

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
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
	// A drop goes on the grid, marked as moved by hand: arranging never
	// moves it.
	for id, p := range m.Nodes {
		if old, ok := l.Nodes[id]; !ok || !at.Before(old.At) {
			p = snapPoint(p)
			l.Nodes[id] = Spot{X: p.X, Y: p.Y, At: at, Hand: true, Parent: old.Parent, Lead: old.Lead, Tree: old.Tree}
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
// name's layout: when a node or project is new, or a node's parent changed
// or it became a lead, everything nobody moved by hand is arranged again
// (see arrange); spots and frames moved by hand never move. project maps an
// agent id to its project's name ("" = none).
func (v *Views) Place(name string, m *Map, project map[string]string, now time.Time) {
	v.mu.Lock()
	l := v.doc.Views[name].normal().clone()
	changed := placeAll(&l, m, project, now.UTC())
	if !changed || !ValidView(name) || len(v.doc.Views) >= MaxViews && v.doc.Views[name].Nodes == nil {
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
// nobody moved by hand is arranged again, so the tree stays a tree. A tile
// moved by hand stays where it was dropped, relinked or not: only Tidy up
// and Re-arrange all (Layout.Rearrange) drop such spots. It reports whether
// it changed l.
func placeAll(l *Layout, m *Map, project map[string]string, now time.Time) bool {
	migrated := l.migrate() // a view from an older arrangement: arrange it once
	missing := migrated || l.Rearrange
	for _, n := range m.Nodes {
		if s, ok := l.Nodes[n.ID]; ok && s.Tree && (s.Parent != n.Parent || n.Role == RoleLead && !s.Lead) {
			if !s.Hand {
				delete(l.Nodes, n.ID) // a tile moved by hand stays: its line goes to it
			}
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
		l.dropAuto()
		arrange(l, m, project, now)
		l.Rearrange = false
	}
	return stampTree(l, m) || missing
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
