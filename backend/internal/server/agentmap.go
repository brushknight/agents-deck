package server

import (
	"encoding/json"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

// getMap: GET /v1/map, the agent map as the caller sees it.
func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agentMap(r))
}

// agentMap is the map of the agents the caller sees. Agents new to the map
// get their spots (saved).
func (s *Server) agentMap(r *http.Request) agentmap.Map {
	agents := mapAgents(s.View(s.Store.Snapshot(), callerOf(r)).Agents)
	var pairs []links.Pair
	if s.Links != nil {
		pairs = s.Links.All()
	}
	var m agentmap.Map
	if s.Positions != nil {
		m = s.Positions.Map(agents, pairs)
	} else {
		m = agentmap.Build(agents, pairs, nil)
	}
	if s.Traffic != nil {
		m.Traffic = s.Traffic.Pairs()
	}
	return m
}

func mapAgents(in []model.Agent) []agentmap.Agent {
	out := make([]agentmap.Agent, 0, len(in))
	for _, a := range in {
		m := agentmap.Agent{ID: a.ID}
		if a.Project != nil {
			m.Project = a.Project.Name
		}
		out = append(out, m)
	}
	return out
}

// MaxPositionsBytes caps a PUT /v1/map/positions body.
const MaxPositionsBytes = 256 << 10

// putPositions: PUT /v1/map/positions, the tiles that moved, the zoom and
// centre, or Tidy up. It never touches the links or the agents.
func (s *Server) putPositions(w http.ResponseWriter, r *http.Request) {
	if s.Positions == nil {
		writeErr(w, http.StatusNotImplemented, "this deck keeps no map positions")
		return
	}
	var m agentmap.Move
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxPositionsBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		writeErr(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := m.Check(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Tidy up lays out the whole deck, whoever asks.
	if err := s.Positions.Apply(m, mapAgents(s.Store.Snapshot().Agents)); err != nil {
		writeErr(w, http.StatusInternalServerError, "the positions weren't saved: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
