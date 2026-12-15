package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentproject"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrank"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	linksvc "github.com/brushknight/agents-deck/backend/internal/application/services/link"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// Links between agents and each agent's rank and project: the agent map's
// lines (GET /v1/links, PUT and DELETE /v1/links/{a}/{b}, PUT
// /v1/agents/{id}/rank and /project). The routes read the body and send the
// command; the link service (application/services/link) runs it, with the
// edit rule (domain/link): who may change what.

// rankBody reads {"rank": n}, 0 to 100.
func rankBody(r *http.Request) (int, error) {
	var body struct {
		Rank *int `json:"rank"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil || body.Rank == nil {
		return 0, errors.New(`body must be {"rank": <0 to 100>}`)
	}
	if *body.Rank < store.MinRank || *body.Rank > store.MaxRank {
		return 0, fmt.Errorf("a rank is %d to %d", store.MinRank, store.MaxRank)
	}
	return *body.Rank, nil
}

// checkRemoteEdit runs the edit rule here, before a rank or project change
// for another machine's agent goes there: that machine sees the call as this
// machine's, not the agent's. It says false when it answered already.
func (s *Server) checkRemoteEdit(w http.ResponseWriter, r *http.Request, id, rest string) bool {
	if r.Method != http.MethodPut || (rest != "rank" && rest != "project") {
		return true
	}
	if linksvc.EditsAll(checked(r)) {
		return true
	}
	var rank *int
	if rest == "rank" {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		n, err := rankBody(&http.Request{Body: io.NopCloser(bytes.NewReader(raw))})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return false
		}
		rank = &n
	}
	if err := s.linkService().MayEdit(checked(r), id, rank); err != nil {
		writeErr(w, statusOf(err), err.Error())
		return false
	}
	return true
}

func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/links", func(w http.ResponseWriter, r *http.Request) {
		ls, err := bus.Ask[linklist.LinkListQuery, []links.Pair](r.Context(), s.commands(), linklist.LinkListQuery{Caller: checked(r)})
		if err != nil {
			s.act(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"links": ls})
	})
	mux.HandleFunc("PUT /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) {
		send(s, w, r, linkset.LinkSetCommand{A: r.PathValue("a"), B: r.PathValue("b"), Caller: checked(r)})
	})
	mux.HandleFunc("DELETE /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) {
		send(s, w, r, linkremove.LinkRemoveCommand{A: r.PathValue("a"), B: r.PathValue("b"), Caller: checked(r)})
	})

	mux.HandleFunc("PUT /v1/agents/{id}/rank", func(w http.ResponseWriter, r *http.Request) {
		n, err := rankBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		send(s, w, r, agentrank.AgentRankCommand{AgentID: r.PathValue("id"), Rank: n, Caller: checked(r)})
	})
	mux.HandleFunc("PUT /v1/agents/{id}/project", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Project *string `json:"project"`
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		if err := json.Unmarshal(raw, &body); err != nil || !bytes.Contains(raw, []byte(`"project"`)) {
			writeErr(w, http.StatusBadRequest, `body must be {"project": "<project id or name>"}, {"project": ""} for none, or {"project": null} for the project of its folder`)
			return
		}
		send(s, w, r, agentproject.AgentProjectCommand{AgentID: r.PathValue("id"), Project: body.Project, Caller: checked(r)})
	})
}

// findProject is the id of the project with this id or name.
func (s *Server) findProject(ref string) (string, bool) {
	if s.Projects == nil {
		return "", false
	}
	for _, p := range s.Projects.ListProjects() {
		if p.ID == ref || strings.EqualFold(p.Name, ref) {
			return p.ID, true
		}
	}
	return "", false
}
