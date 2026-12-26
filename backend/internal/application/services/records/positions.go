package records

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// The map on the feed (collection "map"): a register per tile,
// "spot/<workspace id>" ({"x", "y", "hand", "project"}), and "view" for
// where the map opens ({"zoom", "center"}). Each tile is its own register,
// so tiles dragged on two machines both stay; the same tile dragged on
// both ends where the later drag put it.
const (
	spotPrefix = "spot/"
	viewKey    = "view"
)

// view is where the map opens.
type view struct {
	Zoom   float64        `json:"zoom"`
	Center agentmap.Point `json:"center"`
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
	feed Feed
	ids  IDs
	pos  *agentmap.Positions
	// base is the map as Positions last read or wrote it: the spots by
	// workspace id, and the view (nil: none on the feed). Read and written
	// under the map's lock (its save and Reload).
	base     map[string]agentmap.Spot
	baseView *view
	// shown is the ids the map was last loaded with (see Links.shown).
	shown IDs
}

// OpenPositions is the map on f, its ids turned by ids. The map saves
// every change to the feed.
func OpenPositions(f Feed, ids IDs) (*agentmap.Positions, *Positions, error) {
	p := &Positions{feed: f, ids: ids}
	p.pos = agentmap.New(p.save)
	err := p.Reload()
	return p.pos, p, err
}

// load reads the registers: base, and the map as this machine shows it,
// in positions.json's shape.
func (p *Positions) load() ([]byte, error) {
	regs, err := p.feed.List(CollMap)
	if err != nil {
		return nil, err
	}
	d := positionsDoc{Version: agentmap.Version, Zoom: 1, Agents: map[string]agentmap.Spot{}}
	p.base, p.baseView = map[string]agentmap.Spot{}, nil
	ids := fixed(p.ids)
	p.shown = ids
	for key, raw := range regs {
		if key == viewKey {
			var v view
			if json.Unmarshal(raw, &v) == nil {
				p.baseView = &v
				d.Zoom, d.Center = v.Zoom, v.Center
			}
			continue
		}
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
// against base, each changed spot and the view written to the feed, each
// spot gone deleted. Spots of agents of a machine this one doesn't know
// are left as they are.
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
	for id, s := range d.Agents {
		if g, ok := ids.Global(id); ok {
			next[g] = s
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
		if _, shown := ids.Local(g); !shown { // not on this machine's map: not removed from it either
			next[g] = p.base[g]
			continue
		}
		ops = append(ops, feed.DeleteOp(CollMap, spotPrefix+g))
	}
	v := view{Zoom: d.Zoom, Center: d.Center}
	if p.baseView == nil && (v.Zoom != 1 || v.Center != agentmap.Point{}) || p.baseView != nil && *p.baseView != v {
		ops = append(ops, feed.PutOp(CollMap, viewKey, v))
	}
	if err := p.feed.Do(ops...); err != nil {
		return err
	}
	p.base = next
	if p.baseView != nil || v.Zoom != 1 || v.Center != (agentmap.Point{}) {
		p.baseView = &v
	}
	return nil
}

// Reload brings the registers on the feed into the map.
func (p *Positions) Reload() error { return p.pos.Reload(p.load) }

// Import brings in a positions.json kept before the feed (raw, in this
// machine's ids): each spot whose agent has none on the feed yet, or one
// placed by the map rather than by hand (an import tried again after the
// map placed the agents keeps the old layout), and the view when the feed
// has none. Importing twice adds nothing. It says how many spots it added
// and how many it couldn't turn into workspace ids.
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
		if !ok {
			skipped++
			continue
		}
		if raw, there := regs[spotPrefix+g]; !there || replaceable(raw, s) {
			ops = append(ops, feed.PutOp(CollMap, spotPrefix+g, s))
			added++
		}
	}
	if _, there := regs[viewKey]; !there && d.Zoom > 0 {
		ops = append(ops, feed.PutOp(CollMap, viewKey, view{Zoom: d.Zoom, Center: d.Center}))
	}
	return added, skipped, p.feed.Do(ops...)
}

// RestoreHand puts back the tiles positions.json (raw, in this machine's
// ids) placed by hand that the map moved after the import at since: an
// earlier build placed the map before it had read the project list, so
// every hand-placed tile in a project went to the place for agents with
// none, and was saved there (without hand). A spot is put back when the
// feed has none for its agent, or has one the map placed (not by hand)
// that was written at or after since. A tile moved by hand since the
// import (hand on the feed) is never touched, nor is one written before
// it. It says how many spots it put back.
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
		if !s.Hand {
			continue
		}
		g, ok := ids.Global(id)
		if !ok {
			continue
		}
		r, there := regs[spotPrefix+g]
		if there {
			var now agentmap.Spot
			if json.Unmarshal(r.Value, &now) == nil && (now == s || now.Hand || r.Stamp.Wall < since.UnixMilli()) {
				continue
			}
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
