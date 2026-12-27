package agentmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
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
	// Laid: laid out by Tidy up, which you asked for. With Hand, it ranks
	// above a spot the map placed by itself: on the shared feed a placement
	// the map made by itself never replaces one of them, whenever it was
	// made (services/records).
	Laid bool `json:"laid,omitempty"`
	// Project is the agent's project (lower case, "" for none) when the tile
	// was placed. When the agent's project changes, a tile not placed by
	// hand moves next to its new project's tiles.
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

// Positions keeps the spots in memory, and hands every change to save
// (filestore.OpenPositions writes positions.json; nil keeps them in memory:
// demo, tests).
type Positions struct {
	save func([]byte) error // nil = memory only

	mu      sync.Mutex
	doc     doc
	changed func() // nil: nobody is told (OnChange)
	// gen counts every Remove and Apply. A Place for a deck read before
	// one of them (PlaceAt) is stale: it could bring back the spot of an
	// agent that just left, or undo a Tidy up.
	gen uint64
	// stamp: spots imported from map-views.json that still need their
	// agent's project (see ImportViews).
	stamp map[string]bool
}

// New is an empty map (no spots, zoom 1) that saves with save (nil: in
// memory only).
func New(save func([]byte) error) *Positions {
	return &Positions{save: save, doc: doc{Version: Version, Zoom: 1, Agents: map[string]Spot{}}, stamp: map[string]bool{}}
}

// Open is a map in memory only (path ""). A map kept in positions.json
// opens with filestore.OpenPositions.
func Open(path, legacy string) (*Positions, error) {
	if path != "" {
		return New(nil), errors.New("agentmap: a map in a file opens with filestore.OpenPositions")
	}
	return New(nil), nil
}

// ErrNotPositions: the bytes of positions.json aren't a positions file of
// this version.
var ErrNotPositions = errors.New("not a positions file")

// Restore takes the spots, zoom and centre from the bytes of
// positions.json, or says ErrNotPositions and keeps what it had.
func (p *Positions) Restore(raw []byte) error {
	var d doc
	if err := json.Unmarshal(raw, &d); err != nil || d.Version != Version {
		return ErrNotPositions
	}
	p.mu.Lock()
	p.doc = d.normal()
	p.mu.Unlock()
	return nil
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

// ImportViews takes the "Desk" view of map-views.json (the map's older
// file, read by the caller, never changed; name is for the error): every
// spot where it was, dragged ones still dragged, with its zoom and centre.
// Each imported spot takes its agent's project when the agent is first
// placed, so nothing moves for a project the old file had stamped
// differently.
func (p *Positions) ImportViews(raw []byte, name string) error {
	var old struct {
		Views map[string]struct {
			Zoom   float64         `json:"zoom"`
			Center Point           `json:"center"`
			Nodes  map[string]Spot `json:"nodes"`
		} `json:"views"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("%s: not a views file, nothing imported", name)
	}
	desk, ok := old.Views["Desk"]
	if !ok {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.doc.Zoom, p.doc.Center = desk.Zoom, desk.Center
	for id, s := range desk.Nodes {
		if model.ValidID(id) && len(p.doc.Agents) < MaxSpots {
			p.doc.Agents[id] = Spot{X: s.X, Y: s.Y, Hand: s.Hand, Laid: s.Laid, Project: s.Project}
			p.stamp[id] = true
		}
	}
	p.doc = p.doc.normal()
	return nil
}

// ViewsAsPositions is map-views.json's "Desk" view (ImportViews) in the
// shape of positions.json, for a map kept elsewhere (the shared feed)
// that brings in the older file where there is no positions.json.
func ViewsAsPositions(raw []byte, name string) ([]byte, error) {
	p := New(nil)
	if err := p.ImportViews(raw, name); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return json.Marshal(p.doc)
}

// Map is the map of agents, with a line for each of pairs between two of
// them. It never changes or saves anything: an agent that Place hasn't
// placed yet is shown where Place will put it (place on a copy), so it
// never sits at 0, 0.
func (p *Positions) Map(agents []Agent, pairs []links.Pair) Map {
	p.mu.Lock()
	defer p.mu.Unlock()
	spots := p.doc.Agents
	if wouldPlace(spots, agents) {
		q := &Positions{doc: p.doc, stamp: maps.Clone(p.stamp)}
		q.doc.Agents = maps.Clone(spots)
		q.place(agents)
		spots = q.doc.Agents
	}
	m := Build(agents, pairs, spots)
	m.Zoom, m.Center = p.doc.Zoom, p.doc.Center
	return m
}

// Place gives agents new to the map their spots (see place) and saves when
// that changed anything. The deck calls it when agents join or change
// project; a read never does.
func (p *Positions) Place(agents []Agent) error {
	p.mu.Lock()
	return p.commit(p.place(agents))
}

// Gen is the map's generation: read it before reading the deck, and hand
// both to PlaceAt.
func (p *Positions) Gen() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gen
}

// PlaceAt is Place for a deck read at generation gen. When a Remove or an
// Apply came since, it places nothing and says false: read the deck again.
func (p *Positions) PlaceAt(gen uint64, agents []Agent) (bool, error) {
	p.mu.Lock()
	if p.gen != gen {
		p.mu.Unlock()
		return false, nil
	}
	return true, p.commit(p.place(agents))
}

// wouldPlace says whether place would move or add a tile for agents. (A
// spot imported from map-views.json only takes its agent's project there:
// no tile moves, so a read can leave it to Place.)
func wouldPlace(spots map[string]Spot, agents []Agent) bool {
	if len(agents) == 0 {
		return false
	}
	if len(spots) == 0 {
		return true
	}
	for _, a := range agents {
		s, ok := spots[a.ID]
		if ok && s.Project != strings.ToLower(a.Project) && !s.Hand && !keepHand(s, a) || !ok && len(spots) < MaxSpots {
			return true
		}
	}
	return false
}

// keepHand: a tile placed by hand or laid out by Tidy up in a project stays
// where it is while its agent shows no project. At start the agents may be read before the
// project list is (the deck's index, the shared feed), and moving the tile
// then would undo where it was put for nothing; a project that went away
// leaves the tile where it was put too. Only a move to another project
// re-places it.
func keepHand(s Spot, a Agent) bool { return (s.Hand || s.Laid) && s.Project != "" && a.Project == "" }

// Spots is a copy of every saved spot.
func (p *Positions) Spots() map[string]Spot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.doc.Agents)
}

// place is what placing does to the spots, under mu. It reports whether
// anything changed.
//
//   - With no spots at all, every agent is laid out by project (arrange).
//   - Otherwise it only adds a spot for an agent that has none: the free
//     cell nearest its project's tiles (nearProject). It changes a saved
//     spot only when that agent's project changed, and never one placed
//     by hand: only another drag moves that. A tile laid out by Tidy up
//     moves to its new project and stays laid out, except while its agent
//     shows no project (keepHand). It never removes one: an agent's spot
//     goes when the agent is removed (Remove).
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
		if (ok && (s.Project == own || s.Hand || keepHand(s, a))) || (!ok && len(p.doc.Agents) >= MaxSpots) {
			continue
		}
		delete(p.doc.Agents, a.ID)
		q := nearProject(p.doc.Agents, own)
		p.doc.Agents[a.ID] = Spot{X: q.X, Y: q.Y, Project: own, Laid: ok && s.Laid}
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
	p.gen++
	if m.Zoom != nil {
		p.doc.Zoom = *m.Zoom
	}
	if m.Center != nil {
		p.doc.Center = *m.Center
	}
	if m.Arrange {
		arrange(p.doc.Agents, agents, m.All)
		listed := make(map[string]bool, len(agents))
		for _, a := range agents {
			listed[a.ID] = true
		}
		for id, s := range p.doc.Agents { // laid out because you asked: see Spot.Laid
			if !s.Hand && listed[id] {
				s.Laid = true
				p.doc.Agents[id] = s
			}
		}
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
	p.gen++
	_, ok := p.doc.Agents[id]
	delete(p.doc.Agents, id)
	delete(p.stamp, id)
	if err := p.commit(ok); err != nil {
		log.Printf("map positions: %v", err)
	}
}

// commit saves and tells (OnChange) when changed. Called with mu held; it
// unlocks.
func (p *Positions) commit(changed bool) error {
	if !changed {
		p.mu.Unlock()
		return nil
	}
	var err error
	if p.save != nil {
		var b []byte
		if b, err = json.MarshalIndent(p.doc, "", "  "); err == nil {
			err = p.save(append(b, '\n'))
		}
	}
	tell := p.changed
	p.mu.Unlock()
	if tell != nil {
		tell()
	}
	return err
}

// Reload replaces the spots, zoom and centre with the bytes load gives (in
// the shape of positions.json), without saving them: the map was changed
// where it is kept (on another machine, through the shared feed). load
// runs under the map's lock, so no change here goes in between reading and
// replacing. Whoever OnChange names is told when anything changed. Bytes
// that aren't a positions file are ErrNotPositions, and the map stays as
// it was.
func (p *Positions) Reload(load func() ([]byte, error)) error {
	p.mu.Lock()
	raw, err := load()
	if err != nil {
		p.mu.Unlock()
		return err
	}
	var d doc
	if err := json.Unmarshal(raw, &d); err != nil || d.Version != Version {
		p.mu.Unlock()
		return ErrNotPositions
	}
	d = d.normal()
	if d.Zoom == p.doc.Zoom && d.Center == p.doc.Center && maps.Equal(d.Agents, p.doc.Agents) {
		p.mu.Unlock()
		return nil
	}
	p.gen++ // a Place for a deck read before this could undo it
	p.doc = d
	tell := p.changed
	p.mu.Unlock()
	if tell != nil {
		tell()
	}
	return nil
}

// OnChange names who is told after each change to the spots, the zoom or
// the centre: serve hands the deck's notifier (its map.spots topic). It
// never waits.
func (p *Positions) OnChange(tell func()) {
	p.mu.Lock()
	p.changed = tell
	p.mu.Unlock()
}
