package agentmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

// positions.json: where each agent's tile sits on the map, and the zoom and
// centre the map opens at. Dragging writes here, never to the links or the
// agents.
//
//	{"version": 1, "zoom": 1, "center": {"x": 0, "y": 0},
//	 "agents": {"k3f9a2": {"x": 228, "y": -36, "hand": true, "project": "checkout"}}}

// Limits, in map units.
const (
	Version   = 1
	MaxAgents = 1000 // spots in one move
	MaxSpots  = 4000 // spots kept
	MaxCoord  = 1e6  // positions stay within ±MaxCoord
	MaxZoom   = 8.0  // and the zoom between 1/MaxZoom and MaxZoom
)

// Spot is where one agent's tile sits.
type Spot struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Hand bool    `json:"hand,omitempty"` // dragged there: Tidy up leaves it
	// Project is the agent's project (lower case, "" for none) when the tile
	// was placed. When the agent's project changes, the tile moves next to
	// its new project's tiles.
	Project string `json:"project,omitempty"`
}

type doc struct {
	Version int             `json:"version"`
	Zoom    float64         `json:"zoom"`
	Center  Point           `json:"center"`
	Agents  map[string]Spot `json:"agents"`
}

// Move is PUT /v1/map/positions: only what changed.
type Move struct {
	Zoom   *float64         `json:"zoom,omitempty"`
	Center *Point           `json:"center,omitempty"`
	Nodes  map[string]Point `json:"nodes,omitempty"` // agent id -> its tile's new top-left
	// Arrange is Tidy up: every tile nobody dragged goes back in order by
	// project. With All (Re-arrange all), the dragged ones too.
	Arrange bool `json:"arrange,omitempty"`
	All     bool `json:"all,omitempty"`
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
	if len(m.Nodes) > MaxAgents {
		return fmt.Errorf("at most %d nodes at once", MaxAgents)
	}
	for id, p := range m.Nodes {
		if !model.ValidID(id) {
			return fmt.Errorf("%q isn't an agent id", id)
		}
		if !ok(p.X) || !ok(p.Y) {
			return fmt.Errorf("%s is off the map", id)
		}
	}
	return nil
}

// Positions keeps positions.json: in memory, written on every change.
type Positions struct {
	path string // "" = memory only (demo, tests)

	mu   sync.Mutex
	doc  doc
	subs map[chan struct{}]bool
	// stamp: spots imported from map-views.json that still need their
	// agent's project (see Open).
	stamp map[string]bool
}

// Open reads positions.json at path ("" = memory only). When it doesn't
// exist yet, the "Desk" view of the older map-views.json at legacy (if any)
// comes in once: every spot where it was, dragged ones still dragged, with
// its zoom and centre. Each imported spot takes its agent's project at the
// first read that sees the agent, so nothing moves for a project the old
// file had stamped differently. A broken positions.json is set aside as
// positions.json.bad-<unix time> and the map starts again; so is one that
// can't be read.
func Open(path, legacy string) (*Positions, error) {
	p := &Positions{path: path, doc: doc{Version: Version, Zoom: 1, Agents: map[string]Spot{}}, subs: map[chan struct{}]bool{}, stamp: map[string]bool{}}
	if path == "" {
		return p, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, p.importViews(legacy)
	}
	if err != nil { // there, but can't be read: kept, so the next save can't replace it
		bad := filestore.SetAside(path, err)
		if bad.Aside == "" {
			return p, fmt.Errorf("%s: can't be read, and it can't be set aside: %v", path, bad.Err)
		}
		return p, fmt.Errorf("%s: can't be read (%v); kept as %s, the map starts again", path, err, bad.Aside)
	}
	var d doc
	if err := json.Unmarshal(b, &d); err != nil || d.Version != Version {
		bad := filestore.SetAside(path, errors.New("not a positions file"))
		if bad.Aside == "" {
			return p, fmt.Errorf("%s: not a positions file, and it can't be set aside: %v", path, bad.Err)
		}
		return p, fmt.Errorf("%s: not a positions file (version %d); kept as %s, the map starts again", path, Version, bad.Aside)
	}
	p.doc = d.normal()
	return p, nil
}

func (d doc) normal() doc {
	if !(d.Zoom >= 1/MaxZoom && d.Zoom <= MaxZoom) {
		d.Zoom = 1
	}
	if d.Agents == nil {
		d.Agents = map[string]Spot{}
	}
	return d
}

// importViews takes the "Desk" view of map-views.json (the map's older
// file), if there is one. It is read, never changed.
func (p *Positions) importViews(legacy string) error {
	if legacy == "" {
		return nil
	}
	b, err := os.ReadFile(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var old struct {
		Views map[string]struct {
			Zoom   float64         `json:"zoom"`
			Center Point           `json:"center"`
			Nodes  map[string]Spot `json:"nodes"`
		} `json:"views"`
	}
	if err := json.Unmarshal(b, &old); err != nil {
		return fmt.Errorf("%s: not a views file, nothing imported", legacy)
	}
	desk, ok := old.Views["Desk"]
	if !ok {
		return nil
	}
	p.doc.Zoom, p.doc.Center = desk.Zoom, desk.Center
	for id, s := range desk.Nodes {
		if model.ValidID(id) && len(p.doc.Agents) < MaxSpots {
			p.doc.Agents[id] = Spot{X: s.X, Y: s.Y, Hand: s.Hand, Project: s.Project}
			p.stamp[id] = true
		}
	}
	p.doc = p.doc.normal()
	return nil
}

// Map places agents (see place) and is their map, with a line for each of
// pairs between two of them. A read that placed something saves.
func (p *Positions) Map(agents []Agent, pairs []links.Pair) Map {
	p.mu.Lock()
	changed := p.place(agents)
	m := Build(agents, pairs, p.doc.Agents)
	m.Zoom, m.Center = p.doc.Zoom, p.doc.Center
	_ = p.commit(changed) // a failed write places them again next time
	return m
}

// Spots is a copy of every saved spot.
func (p *Positions) Spots() map[string]Spot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.doc.Agents)
}

// place is what a read does to the spots, under mu. It reports whether
// anything changed.
//
//   - With no spots at all, every agent is laid out by project (arrange).
//   - Otherwise a read only adds a spot for an agent that has none: the free
//     cell nearest its project's tiles (nearProject). It changes a saved
//     spot only when that agent's project changed, dragged or not. It never
//     removes one: an agent's spot goes when the agent is removed (Remove).
func (p *Positions) place(agents []Agent) bool {
	if len(agents) == 0 {
		return false
	}
	if len(p.doc.Agents) == 0 {
		arrange(p.doc.Agents, agents, false)
		return true
	}
	changed := false
	for _, a := range agents {
		own := strings.ToLower(a.Project)
		s, ok := p.doc.Agents[a.ID]
		if ok && p.stamp[a.ID] {
			delete(p.stamp, a.ID)
			s.Project = own
			p.doc.Agents[a.ID] = s
			changed = true
		}
		if (ok && s.Project == own) || (!ok && len(p.doc.Agents) >= MaxSpots) {
			continue
		}
		delete(p.doc.Agents, a.ID)
		q := nearProject(p.doc.Agents, own)
		p.doc.Agents[a.ID] = Spot{X: q.X, Y: q.Y, Project: own}
		changed = true
	}
	return changed
}

// Apply saves a move. agents is the deck now: Tidy up lays them out, and a
// tile dropped for an agent with no spot yet takes its project from here.
func (p *Positions) Apply(m Move, agents []Agent) error {
	if err := m.Check(); err != nil {
		return err
	}
	p.mu.Lock()
	if m.Zoom != nil {
		p.doc.Zoom = *m.Zoom
	}
	if m.Center != nil {
		p.doc.Center = *m.Center
	}
	if m.Arrange {
		arrange(p.doc.Agents, agents, m.All)
	}
	project := make(map[string]string, len(agents))
	for _, a := range agents {
		project[a.ID] = strings.ToLower(a.Project)
	}
	// A drop goes on the grid, marked as dragged: Tidy up leaves it.
	for id, q := range m.Nodes {
		old, ok := p.doc.Agents[id]
		if !ok {
			if len(p.doc.Agents) >= MaxSpots {
				continue
			}
			old.Project = project[id]
		}
		q = snapPoint(q)
		p.doc.Agents[id] = Spot{X: q.X, Y: q.Y, Hand: true, Project: old.Project}
	}
	return p.commit(true)
}

// Remove forgets an agent's spot: the store calls it when the agent is
// removed from the deck.
func (p *Positions) Remove(id string) {
	p.mu.Lock()
	_, ok := p.doc.Agents[id]
	delete(p.doc.Agents, id)
	delete(p.stamp, id)
	if err := p.commit(ok); err != nil {
		log.Printf("map positions: %v", err)
	}
}

// commit writes the file and tells subscribers when changed. Called with mu
// held; it unlocks.
func (p *Positions) commit(changed bool) error {
	if !changed {
		p.mu.Unlock()
		return nil
	}
	var err error
	if p.path != "" {
		var b []byte
		if b, err = json.MarshalIndent(p.doc, "", "  "); err == nil {
			if err = os.MkdirAll(filepath.Dir(p.path), 0o700); err == nil {
				err = writeFile(p.path, append(b, '\n'))
			}
		}
	}
	subs := make([]chan struct{}, 0, len(p.subs))
	for c := range p.subs {
		subs = append(subs, c)
	}
	p.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	return err
}

// Subscribe returns a channel that ticks when the positions change, and the
// function that stops it.
func (p *Positions) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	p.mu.Lock()
	p.subs[c] = true
	p.mu.Unlock()
	return c, func() {
		p.mu.Lock()
		delete(p.subs, c)
		p.mu.Unlock()
	}
}

// writeFile replaces path with data atomically, readable by the owner only.
func writeFile(path string, data []byte) error { return filestore.Write(path, data) }
