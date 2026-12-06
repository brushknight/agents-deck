package server

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/teams"
)

// MaxTeamsBytes caps a PUT /v1/teams body.
const MaxTeamsBytes = 256 << 10

// teamFile is the team file as it stands (empty when the deck keeps none).
func (s *Server) teamFile() teams.File {
	if s.Teams == nil {
		return teams.Empty()
	}
	return s.Teams.Get()
}

// getTeams: GET /v1/teams, the team file.
func (s *Server) getTeams(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.teamFile())
}

// putTeams: PUT /v1/teams, the whole team file, checked before it is saved
// (ids well formed, no loops, one parent per agent).
func (s *Server) putTeams(w http.ResponseWriter, r *http.Request) {
	if s.Teams == nil {
		writeErr(w, http.StatusNotImplemented, "the team file can't be changed here")
		return
	}
	var f teams.File
	dec := json.NewDecoder(io.LimitReader(r.Body, MaxTeamsBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		writeErr(w, http.StatusBadRequest, `body must be the team file: {"version": 1, "root", "teams": [...], "reportsTo": {...}}`)
		return
	}
	if err := s.Teams.Set(f); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Store.Touch() // parents and roles changed on every screen
	w.WriteHeader(http.StatusNoContent)
}

// getMap: GET /v1/map?view=<name>&open=1, the agent map of one view (open:
// the page is opening it, so it may make the one-time fix).
func (s *Server) getMap(w http.ResponseWriter, r *http.Request) {
	view, ok := viewOf(r)
	if !ok {
		writeErr(w, http.StatusBadRequest, "view is up to 40 letters, digits, spaces, - and _")
		return
	}
	writeJSON(w, http.StatusOK, s.agentMap(r, view))
}

// agentMap is the map of view as the caller sees it.
func (s *Server) agentMap(r *http.Request, view string) teams.Map {
	agents := s.View(s.Store.Snapshot(), callerOf(r)).Agents
	known := s.Teams == nil || s.Teams.Known() // before the file: a later save only makes it newer
	m := teams.BuildMap(s.teamFile(), agents, view)
	// Gone agents' spots go only with the team file known, the deck's full
	// agent list, and no other machines (theirs come and go with them).
	if known && s.DeckSettled != nil && s.DeckSettled() && (s.Node == nil || len(s.Node.List()) == 0) {
		all := s.Store.Snapshot().Agents
		ids := make([]string, len(all))
		for i, a := range all {
			ids[i] = a.ID
		}
		m.OnDeck(ids)
	}
	if s.Views != nil {
		project := make(map[string]string, len(agents))
		for _, a := range agents {
			if a.Project != nil {
				project[a.ID] = a.Project.Name
			}
		}
		// Every read places only the agents that have to move (a new one, or
		// one the team file links to a new manager); only the read that
		// opens the map (?open=1) may also make the one-time fix and forget
		// gone agents' spots. Until the team file is known (read, or none
		// there), nothing is saved: placing on the flat tree would stamp
		// every new agent with the top agent.
		open := r.URL.Query().Get("open") == "1"
		if !known {
			s.Views.Show(view, &m, project, time.Now(), open)
		} else if open {
			s.Views.Place(view, &m, project, time.Now())
		} else {
			s.Views.PlaceLive(view, &m, project, time.Now())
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
		return teams.DefaultView, true
	}
	return v, teams.ValidView(v)
}

// MaxViewBytes caps a PUT /v1/map/views body.
const MaxViewBytes = 256 << 10

// putView: PUT /v1/map/views/{name}, the positions and group frames that
// moved (and the zoom and centre, when they changed). It never touches the
// team file.
func (s *Server) putView(w http.ResponseWriter, r *http.Request) {
	if s.Views == nil {
		writeErr(w, http.StatusNotImplemented, "this deck keeps no map positions")
		return
	}
	var m teams.Move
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
