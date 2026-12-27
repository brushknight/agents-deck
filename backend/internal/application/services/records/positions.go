package records

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// The map on the feed (collection "map"): a register per tile,
// "spot/<workspace id>" ({"x", "y", "hand", "laid", "project"}). Each tile
// is its own register, so tiles dragged on two machines both stay.
//
// Where the map opens (zoom and centre) is each machine's own (View): each
// screen keeps its own. An earlier build kept it on the feed as "view";
// OpenPositions takes it from there once and removes it.
const (
	spotPrefix = "spot/"
	viewKey    = "view"
)

// How the writes of one tile rank (replica.RankBy), before the later one
// wins:
//
//   - 2: a tile placed by hand or laid out by Tidy up (what you asked for),
//     and a removed one: only the agent's own machine removes a tile (its
//     agent went, or the machine was renamed: save and Tidy up never
//     remove another machine's agent's tile);
//   - 1: a tile the map placed by itself, written by the machine whose
//     agent it is, as its seal proves (a write without one, from before
//     entries were sealed, may name any machine: it ranks 0);
//   - 0: a tile the map placed by itself on another machine, or one an
//     earlier build brought in from another machine's positions.json.
//
// So a placement the map made by itself never replaces one you made,
// whenever and wherever it was made; for the map's own placements, the
// agent's machine wins. A drag on any machine replaces any tile, since it
// ranks 2 and is the latest. Every machine ranks a write the same, from the
// write alone, so the copies still end up the same.
func spotRank(e replica.Entry) int {
	g, ok := strings.CutPrefix(e.Key, spotPrefix)
	if !ok || e.Kind != replica.Register {
		return 0
	}
	if e.Deleted {
		return 2
	}
	var s agentmap.Spot
	if json.Unmarshal(e.Value, &s) == nil && (s.Hand || s.Laid) {
		return 2
	}
	if _, owner, ok := strings.Cut(g, "@"); ok && owner == e.Stamp.Node && e.Seal != nil {
		return 1
	}
	return 0
}

func init() { replica.RankBy(CollMap, spotRank) }

// View is where this machine's map opens.
type View struct {
	Zoom   float64        `json:"zoom"`
	Center agentmap.Point `json:"center"`
}

// ViewStore keeps this machine's View (a file in its data folder). Load's
// found is false when there is none yet.
type ViewStore interface {
	Load() (v View, found bool, err error)
	Save(View) error
}

// positionsDoc is positions.json's shape, which agentmap.Positions reads.
type positionsDoc struct {
	Version int                      `json:"version"`
	Zoom    float64                  `json:"zoom"`
	Center  agentmap.Point           `json:"center"`
	Agents  map[string]agentmap.Spot `json:"agents"`
}

// Positions keeps an agentmap.Positions on the feed: its saves go to the
// registers, and Reload brings what other machines changed into it.
type Positions struct {
	feed  Feed
	ids   IDs
	views ViewStore // nil: the view is kept in memory only
	view  View
	pos   *agentmap.Positions
	// base is the map's spots as Positions last read or wrote them, by
	// workspace id. Read and written under the map's lock (its save and
	// Reload).
	base map[string]agentmap.Spot
	// shown is the ids the map was last loaded with (see Links.shown).
	shown IDs
}

// OpenPositions is the map on f, its ids turned by ids, and where it opens
// kept in views (nil: in memory). The map saves every change of a tile to
// the feed, and of the view to views. A view an earlier build kept on the
// feed is this machine's when views has none yet, and is taken off the
// feed.
func OpenPositions(f Feed, ids IDs, views ViewStore) (*agentmap.Positions, *Positions, error) {
	p := &Positions{feed: f, ids: ids, views: views, view: View{Zoom: 1}}
	p.pos = agentmap.New(p.save)
	if err := p.openView(); err != nil {
		return p.pos, p, err
	}
	err := p.Reload()
	return p.pos, p, err
}

// openView reads this machine's view, else the one on the feed (an earlier
// build's), and takes that off the feed.
func (p *Positions) openView() error {
	var shared View
	onFeed, err := p.feed.Get(CollMap, viewKey, &shared)
	if err != nil {
		return err
	}
	have := false
	if p.views != nil {
		v, found, err := p.views.Load()
		if err != nil {
			return err
		}
		if found && v.Zoom > 0 {
			p.view, have = v, true
		}
	}
	if !have && onFeed && shared.Zoom > 0 {
		p.view = shared
		if p.views != nil {
			if err := p.views.Save(shared); err != nil {
				return err
			}
		}
	}
	if onFeed {
		return p.feed.Do(feed.DeleteOp(CollMap, viewKey))
	}
	return nil
}

// load reads the registers: base, and the map as this machine shows it,
// in positions.json's shape.
func (p *Positions) load() ([]byte, error) {
	regs, err := p.feed.List(CollMap)
	if err != nil {
		return nil, err
	}
	d := positionsDoc{Version: agentmap.Version, Zoom: p.view.Zoom, Center: p.view.Center, Agents: map[string]agentmap.Spot{}}
	p.base = map[string]agentmap.Spot{}
	ids := fixed(p.ids)
	p.shown = ids
	for key, raw := range regs {
		g, ok := strings.CutPrefix(key, spotPrefix)
		if !ok {
			continue
		}
		var s agentmap.Spot
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		p.base[g] = s
		if id, ok := ids.Local(g); ok {
			d.Agents[id] = s
		}
	}
	return json.Marshal(d)
}

// save is the map's saver: what it holds now (positions.json's bytes)
// against base, each changed spot written to the feed, each spot gone
// deleted, and the view kept on this machine. Spots of agents of a machine
// this one doesn't know are left as they are.
func (p *Positions) save(raw []byte) error {
	var d positionsDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	ids := p.shown
	if ids == nil {
		ids = fixed(p.ids)
	}
	next := map[string]agentmap.Spot{}
	var now IDs // the machines as they are now, read once if needed
	for id, s := range d.Agents {
		if g, ok := ids.Global(id); ok {
			next[g] = s
			continue
		}
		// Another machine's agent this map couldn't name when it was read
		// (the machines weren't known yet, as at start): named with the
		// machines as they are now, so its first spot is saved like a
		// local tile's, rather than laid out again on every read. A spot
		// already saved for it stays: the next read shows that one.
		if now == nil {
			now = fixed(p.ids)
		}
		if g, ok := now.Global(id); ok {
			if old, saved := p.base[g]; saved {
				next[g] = old
			} else {
				next[g] = s
			}
		}
	}
	var ops []feed.Op
	for g, s := range next {
		if old, ok := p.base[g]; !ok || old != s {
			ops = append(ops, feed.PutOp(CollMap, spotPrefix+g, s))
		}
	}
	for g := range p.base {
		if _, ok := next[g]; ok {
			continue
		}
		// Not on this machine's map, or another machine's agent: only the
		// agent's own machine removes its tile (spotRank ranks a removal
		// above any placement).
		if l, shown := ids.Local(g); !shown || strings.Contains(l, "@") {
			next[g] = p.base[g]
			continue
		}
		ops = append(ops, feed.DeleteOp(CollMap, spotPrefix+g))
	}
	if err := p.feed.Do(ops...); err != nil {
		return err
	}
	p.base = next
	if v := (View{Zoom: d.Zoom, Center: d.Center}); v != p.view && v.Zoom > 0 {
		if p.views != nil {
			if err := p.views.Save(v); err != nil {
				return err
			}
		}
		p.view = v
	}
	return nil
}

// Reload brings the registers on the feed into the map.
func (p *Positions) Reload() error { return p.pos.Reload(p.load) }

// Import brings in a positions.json kept before the feed (raw, in this
// machine's ids): the spots of this machine's own agents, each whose agent
// has none on the feed yet, or one placed by the map rather than by hand
// (an import tried again after the map placed the agents keeps the old
// layout). Spots there for other machines' agents are left out: that map
// placed them for its own screen, and each machine brings in its own
// agents' tiles. Where the map opens stays this machine's (OpenPositions).
// Importing twice adds nothing. It says how many spots it added and how
// many it left out.
func (p *Positions) Import(raw []byte) (added, skipped int, err error) {
	var d positionsDoc
	if err := json.Unmarshal(raw, &d); err != nil || d.Version != agentmap.Version {
		return 0, 0, agentmap.ErrNotPositions
	}
	regs, err := p.feed.List(CollMap)
	if err != nil {
		return 0, 0, err
	}
	ids := fixed(p.ids)
	var ops []feed.Op
	for id, s := range d.Agents {
		g, ok := ids.Global(id)
		if !ok || strings.Contains(id, "@") { // another machine's agent
			skipped++
			continue
		}
		if raw, there := regs[spotPrefix+g]; !there || replaceable(raw, s) {
			ops = append(ops, feed.PutOp(CollMap, spotPrefix+g, s))
			added++
		}
	}
	return added, skipped, p.feed.Do(ops...)
}

// StartWindow is how long after the import a write of this machine's own,
// not by hand and not laid out, is taken for the earlier build's placement
// at start (RestoreHand).
const StartWindow = 10 * time.Minute

// RestoreHand puts back the tiles positions.json (raw, in this machine's
// ids) placed by hand that earlier builds replaced, as placed by hand, so
// they rank above any placement the map made by itself (spotRank). Two
// shapes are put back, and only those, for this machine's own agents:
//
//   - one an earlier build wrote at or after the import at since: it placed
//     the map before it had read the project list, so a tile placed by
//     hand in a project went to the place for agents with none, saved
//     without hand and without a project; or, within StartWindow of the
//     import, whatever its project (that build's placement at start, for
//     an agent whose project's folders it could read). A later one with a
//     project is a Re-arrange all, and stays;
//   - one another machine wrote, not by hand and not laid out by Tidy up,
//     whatever its project and whenever: that machine's map placed this
//     machine's agent by itself, and before tiles were ranked its later
//     write replaced the one placed by hand everywhere.
//
// A spot gone from the feed (its agent removed), and one placed by hand
// or laid out by Tidy up since, stay as they are. It says how many spots
// it put back.
func (p *Positions) RestoreHand(raw []byte, since time.Time) (int, error) {
	var d positionsDoc
	if err := json.Unmarshal(raw, &d); err != nil || d.Version != agentmap.Version {
		return 0, agentmap.ErrNotPositions
	}
	regs, err := p.feed.ListStamped(CollMap)
	if err != nil {
		return 0, err
	}
	ids := fixed(p.ids)
	var ops []feed.Op
	for id, s := range d.Agents {
		if !s.Hand || strings.Contains(id, "@") {
			continue
		}
		g, ok := ids.Global(id)
		if !ok {
			continue
		}
		r, there := regs[spotPrefix+g]
		if !there {
			continue
		}
		var now agentmap.Spot
		if json.Unmarshal(r.Value, &now) != nil || now == s || now.Hand || now.Laid {
			continue
		}
		_, owner, _ := strings.Cut(g, "@")
		after := r.Stamp.Wall >= since.UnixMilli()
		atStart := after && r.Stamp.Wall < since.Add(StartWindow).UnixMilli()
		movedHere := atStart || (after && now.Project == "" && s.Project != "")
		if !movedHere && r.Stamp.Node == owner && r.Proven {
			continue
		}
		ops = append(ops, feed.PutOp(CollMap, spotPrefix+g, s))
	}
	if len(ops) == 0 {
		return 0, nil
	}
	if err := p.feed.Do(ops...); err != nil {
		return 0, err
	}
	return len(ops), p.Reload()
}

// replaceable: the spot on the feed (raw) was placed by the map, not by
// hand, and an imported spot s differs from it.
func replaceable(raw json.RawMessage, s agentmap.Spot) bool {
	var old agentmap.Spot
	if json.Unmarshal(raw, &old) != nil {
		return true
	}
	return !old.Hand && old != s
}
