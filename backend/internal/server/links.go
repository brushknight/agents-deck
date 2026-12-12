package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// Links between agents and each agent's rank and project: the agent map's
// lines (GET /v1/links, PUT and DELETE /v1/links/{a}/{b}, PUT
// /v1/agents/{id}/rank and /project).
//
// Who may change what: the page, agentctl and devices change anything
// (their scope is checked already). An agent calling over MCP changes the
// links, rank and project of agents ranked below it, and itself: it may
// lower its own rank, set its own project, and link itself with anyone. An
// MCP call the deck can't match to an agent changes nothing.
//
// The rule is advisory: it keeps agents from tripping over each other, not
// a security check. The sender is what the caller says (sender.go), so a
// process holding a token can name another agent; the token's scope is the
// boundary.

// errUnknownCaller: an MCP call from an agent the deck can't tell.
var errUnknownCaller = errors.New("the deck can't tell which agent is calling, so it can't check what it may change; call from an agent the deck knows")

// editor is who is changing links or ranks: an agent's id, or "" with
// all true for the page, agentctl and devices.
func editor(r *http.Request) (agent string, all bool, err error) {
	who := callerIs(r)
	switch {
	case who.Kind != access.KindToken:
		return "", true, nil
	case who.Agent != "":
		return who.Agent, false, nil
	}
	return "", false, errUnknownCaller
}

// ranks is every agent on the deck (other machines' too) and its rank.
func (s *Server) ranks() map[string]int {
	out := map[string]int{}
	for _, a := range s.Store.Snapshot().Agents {
		out[a.ID] = a.Rank
	}
	return out
}

// mayLink says why agent (ranked in ranks) may not link or unlink a and b,
// or nil when it may: it is one end, or both ends rank below it.
func mayLink(agent string, ranks map[string]int, a, b string) error {
	if agent == a || agent == b {
		return nil
	}
	mine := ranks[agent]
	for _, id := range []string{a, b} {
		if ranks[id] >= mine {
			return fmt.Errorf("%s ranks %d, not below %s (%d): an agent changes the links of agents ranked below it, and its own", id, ranks[id], agent, mine)
		}
	}
	return nil
}

// mayRank says why agent may not give id the rank n, or nil when it may: it
// lowers its own, or id ranks below it and stays below it.
func mayRank(agent string, ranks map[string]int, id string, n int) error {
	mine := ranks[agent]
	switch {
	case id == agent && n > mine:
		return fmt.Errorf("an agent may lower its own rank (%d), not raise it", mine)
	case id == agent:
		return nil
	case ranks[id] >= mine:
		return fmt.Errorf("%s ranks %d, not below %s (%d): an agent changes the ranks of agents ranked below it", id, ranks[id], agent, mine)
	case n >= mine:
		return fmt.Errorf("an agent ranks others below itself (%d), not %d", mine, n)
	}
	return nil
}

// mayProject says why agent may not set id's project, or nil when it may:
// it is itself, or id ranks below it.
func mayProject(agent string, ranks map[string]int, id string) error {
	if id == agent || ranks[id] < ranks[agent] {
		return nil
	}
	return fmt.Errorf("%s ranks %d, not below %s (%d): an agent sets the project of agents ranked below it, and its own", id, ranks[id], agent, ranks[agent])
}

// mayEdit runs the edit rule for a change to agent id's rank or project
// (rank: the new rank; nil for a project change). It answers the request
// and says false when the change isn't allowed.
func (s *Server) mayEdit(w http.ResponseWriter, r *http.Request, id string, rank *int) bool {
	agent, all, err := editor(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return false
	}
	if all {
		return true
	}
	ranks := s.ranks()
	if _, ok := ranks[agent]; !ok {
		writeErr(w, http.StatusForbidden, errUnknownCaller.Error())
		return false
	}
	if _, ok := ranks[id]; !ok {
		writeErr(w, http.StatusNotFound, "no agent "+id)
		return false
	}
	if rank != nil {
		err = mayRank(agent, ranks, id, *rank)
	} else {
		err = mayProject(agent, ranks, id)
	}
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return false
	}
	return true
}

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
	if _, all, err := editor(r); all && err == nil {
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
	return s.mayEdit(w, r, id, rank)
}

func (s *Server) linkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/links", func(w http.ResponseWriter, r *http.Request) {
		ls := []links.Pair{}
		if s.Links != nil {
			ls = s.Links.All()
		}
		writeJSON(w, http.StatusOK, map[string]any{"links": ls})
	})
	change := func(w http.ResponseWriter, r *http.Request, link bool) {
		if s.Links == nil {
			writeErr(w, http.StatusNotFound, "this deck keeps no links")
			return
		}
		a, b := r.PathValue("a"), r.PathValue("b")
		if _, err := links.NewPair(a, b); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		agent, all, err := editor(r)
		if err != nil {
			writeErr(w, http.StatusForbidden, err.Error())
			return
		}
		ranks := s.ranks()
		if link { // a link is made between agents on the deck; any link can go
			for _, id := range []string{a, b} {
				if _, ok := ranks[id]; !ok {
					writeErr(w, http.StatusNotFound, "no agent "+id)
					return
				}
			}
		}
		if !all {
			if _, ok := ranks[agent]; !ok {
				writeErr(w, http.StatusForbidden, errUnknownCaller.Error())
				return
			}
			if err := mayLink(agent, ranks, a, b); err != nil {
				writeErr(w, http.StatusForbidden, err.Error())
				return
			}
		}
		var changed bool
		if link {
			changed, err = s.Links.Link(a, b)
		} else {
			changed, err = s.Links.Unlink(a, b)
		}
		switch {
		case errors.Is(err, links.ErrFull):
			writeErr(w, http.StatusConflict, err.Error())
		case err != nil:
			writeErr(w, http.StatusInternalServerError, err.Error())
		case !link && !changed:
			writeErr(w, http.StatusNotFound, a+" and "+b+" aren't linked")
		default:
			if changed {
				s.Store.Touch()
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	mux.HandleFunc("PUT /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) { change(w, r, true) })
	mux.HandleFunc("DELETE /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) { change(w, r, false) })

	mux.HandleFunc("PUT /v1/agents/{id}/rank", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		n, err := rankBody(r)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if !s.mayEdit(w, r, id, &n) {
			return
		}
		if err := s.Store.SetRank(id, n); err != nil {
			s.storeErr(w, id, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /v1/agents/{id}/project", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var body struct {
			Project *string `json:"project"`
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		if err := json.Unmarshal(raw, &body); err != nil || !bytes.Contains(raw, []byte(`"project"`)) {
			writeErr(w, http.StatusBadRequest, `body must be {"project": "<project id or name>"}, {"project": ""} for none, or {"project": null} for the project of its folder`)
			return
		}
		var set *string
		if body.Project != nil {
			pid := ""
			if *body.Project != "" {
				p, ok := s.findProject(*body.Project)
				if !ok {
					writeErr(w, http.StatusBadRequest, "no project "+*body.Project)
					return
				}
				pid = p
			}
			set = &pid
		}
		if !s.mayEdit(w, r, id, nil) {
			return
		}
		if err := s.Store.SetProject(id, set); err != nil {
			s.storeErr(w, id, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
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

func (s *Server) storeErr(w http.ResponseWriter, id string, err error) {
	if errors.Is(err, store.ErrNoAgent) {
		writeErr(w, http.StatusNotFound, "no agent "+id)
		return
	}
	writeErr(w, http.StatusBadRequest, err.Error())
}
