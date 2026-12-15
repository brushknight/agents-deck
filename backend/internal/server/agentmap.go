package server

import (
	"encoding/json"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/mapmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	readmap "github.com/brushknight/agents-deck/backend/internal/application/readmodel/agentmap"
	mapsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// getMap: GET /v1/map, the agent map as the caller sees it. It never saves:
// an agent gets its spot when it joins the deck (MapService().Follow).
func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	m, err := bus.Ask[mapget.MapGetQuery, agentmap.Map](r.Context(), s.commands(), mapget.MapGetQuery{Caller: checked(r)})
	if err != nil {
		s.act(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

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
const MaxPositionsBytes = 256 << 10

// putPositions: PUT /v1/map/positions, the tiles that moved, the zoom and
// centre, or Tidy up. It never touches the links or the agents.
func (s *Server) putPositions(w http.ResponseWriter, r *http.Request) {
	var m agentmap.Move
	if s.Positions != nil { // a deck that keeps none refuses any body (the service says so)
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxPositionsBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			writeErr(w, http.StatusBadRequest, "bad body: "+err.Error())
			return
		}
	}
	send(s, w, r, mapmove.MapMoveCommand{Move: m, Caller: checked(r)})
}
