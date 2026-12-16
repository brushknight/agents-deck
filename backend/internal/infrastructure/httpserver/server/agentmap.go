package server

import (
	readmap "github.com/brushknight/agents-deck/backend/internal/application/readmodel/agentmap"
	mapsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// mapModel is the map read model over the server's parts, asked on every
// read.
func (s *Server) mapModel() *readmap.Model {
	return readmap.New(func() readmap.Sources {
		src := readmap.Sources{Spots: s.Positions, Agents: func(by access.Caller) []model.Agent {
			viewer := by.String()
			if viewer == "" {
				viewer = "local"
			}
			d := s.DeckModel()
			return d.View(d.Snapshot(), viewer).Agents
		}}
		if s.Links != nil {
			src.Links = s.Links.All
		}
		if s.Traffic != nil {
			src.Pairs = func() []traffic.Pair { return s.Traffic.Pairs() }
		}
		return src
	})
}

// MapService runs the map's writes: moves, and placing every agent that
// joins the deck (serve runs its Follow).
func (s *Server) MapService() *mapsvc.Service {
	return mapsvc.NewService(func() mapsvc.Parts {
		return mapsvc.Parts{Positions: s.Positions, Deck: s.DeckModel()}
	})
}

// MaxPositionsBytes caps a PUT /v1/map/positions body.
const MaxPositionsBytes = httpapi.MaxPositionsBytes
