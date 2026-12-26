// Package agentmap is the agent map's read model: the map of the agents a
// caller sees, built from the deck, the links, the spots and the traffic.
// It never saves: an agent gets its spot when it joins the deck
// (services/agentmap places it), and a read only shows where it is or will
// be. The mapget query asks it.
package agentmap

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// Sources is what the map is built from. Agents is the one it can't do
// without; a nil other gives none of what it gives.
type Sources struct {
	// Agents is the deck as by sees it (the magic trick hides some agents
	// from some screens): the map shows those, and no line to any other.
	Agents func(by access.Caller) []model.Agent
	Links  func() []links.Pair   // every link
	Spots  *agentmap.Positions   // where the tiles sit; nil: every tile at 0, 0
	Pairs  func() []traffic.Pair // the traffic of the last day
}

// Model builds the map from the sources sources gives, asked on every
// read, so a source wired later counts.
type Model struct{ sources func() Sources }

// New is the map read model over sources.
func New(sources func() Sources) *Model { return &Model{sources: sources} }

// Map is the map as by sees it.
func (m *Model) Map(by access.Caller) agentmap.Map {
	src := m.sources()
	var agents []agentmap.Agent
	if src.Agents != nil {
		agents = agentmap.FromDeck(src.Agents(by))
	} else {
		agents = []agentmap.Agent{}
	}
	var pairs []links.Pair
	if src.Links != nil {
		pairs = src.Links()
	}
	var out agentmap.Map
	if src.Spots != nil {
		out = src.Spots.Map(agents, pairs)
	} else {
		out = agentmap.Build(agents, pairs, nil)
	}
	if src.Pairs != nil {
		out.Traffic = src.Pairs()
	}
	return out
}

// Get answers the mapget query.
func (m *Model) Get(_ context.Context, q mapget.MapGetQuery) (agentmap.Map, error) {
	return m.Map(q.Caller), nil
}

// Register puts the map query on b.
func Register(b *bus.Bus, m *Model) {
	bus.Register(b, m.Get)
}
