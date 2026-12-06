package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/links"
)

// getMap: GET /v1/map?view=<name>[&open=1], the agent map of one view. Only
// the read that opens the map (open=1) saves positions.
func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	view, ok := viewOf(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "view is up to 40 letters, digits, spaces, - and _")
		return
	}
	writeJSON(w, http.StatusOK, s.agentMap(r, view, r.URL.Query().Get("open") == "1"))
}

// agentMap is the map of view as the caller sees it; open: as the map opens
// (positions saved, gone agents forgotten).
func (s *Server) agentMap(r *http.Request, view string, open bool) agentmap.Map {
	all := s.Store.Snapshot()
	agents := s.View(all, callerOf(r)).Agents
	var pairs []links.Pair
	if s.Links != nil {
		pairs = s.Links.All()
	}
	m := agentmap.Build(agents, pairs, view)
	if s.Views != nil {
		project := make(map[string]string, len(agents))
		for _, a := range agents {
			if a.Project != nil {
				project[a.ID] = a.Project.Name
			}
		}
		// Only the open of a caller that sees the whole deck saves: a device
		// shown fewer agents must not save its subset. Spots of agents gone
		// from the deck are forgotten only once the deck has its full list
		// and no other machine is joined (theirs come and go with them).
		if open && len(agents) == len(all.Agents) {
			var deck map[string]bool
			if s.DeckSettled != nil && s.DeckSettled() && (s.Node == nil || len(s.Node.List()) == 0) {
				deck = make(map[string]bool, len(all.Agents))
				for _, a := range all.Agents {
					deck[a.ID] = true
				}
			}
			s.Views.Place(view, &m, project, deck, time.Now())
		} else {
			s.Views.Show(view, &m, project, time.Now())
		}
	}
	if s.Traffic != nil {
		m.Traffic = s.Traffic.Pairs()
	}
	return m
}

// viewOf is the view a request names (?view=), or the default one.
func viewOf(r *http.Request) (string, bool) {
	v := r.URL.Query().Get("view")
	if v == "" {
		return agentmap.DefaultView, true
	}
	return v, agentmap.ValidView(v)
}

// MaxViewBytes caps a PUT /v1/map/views body.
const MaxViewBytes = 256 << 10

// putView: PUT /v1/map/views/{name}, the positions and group frames that
// moved (and the zoom and centre, when they changed). It never touches the
// links or the agents.
func (s *Server) putView(w http.ResponseWriter, r *http.Request) {
	if s.Views == nil {
		writeErr(w, http.StatusNotImplemented, "this deck keeps no map positions")
		return
	}
	var m agentmap.Move
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxViewBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		writeErr(w, http.StatusBadRequest, "bad body: "+err.Error())
		return
	}
	if err := s.Views.Apply(r.PathValue("name"), m, time.Now()); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
