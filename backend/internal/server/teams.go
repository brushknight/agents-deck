package server

import (
	"encoding/json"
	"io"
	"net/http"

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
	w.WriteHeader(http.StatusNoContent)
}
