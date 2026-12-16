package server

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	linksvc "github.com/brushknight/agents-deck/backend/internal/application/services/link"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Links between agents and each agent's rank and project: the agent map's
// lines. Their routes are the HTTP adapter's (infrastructure/httpserver/
// handlers/link and handlers/agent); the link service
// (application/services/link) runs them, with the edit rule (domain/link):
// who may change what. A rank or project change for another machine's
// agent is checked here before it goes there.

// checkRemoteEdit runs the edit rule here, before a rank or project change
// for another machine's agent goes there: that machine sees the call as this
// machine's, not the agent's. It says false when it answered already.
func (s *Server) checkRemoteEdit(w http.ResponseWriter, r *http.Request, id, rest string) bool {
	code, err := s.remoteEdit(checked(r), r.Method, id, rest, func() []byte {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return raw
	})
	if err != nil {
		httpapi.WriteError(w, code, err.Error())
		return false
	}
	return true
}

// remoteEdit is checkRemoteEdit for by, whatever sent the call: nil when
// the change may go to the other machine, else the status and why not.
// body is the call's body, read only for a rank.
func (s *Server) remoteEdit(by access.Caller, method, id, rest string, body func() []byte) (int, error) {
	if method != http.MethodPut || (rest != "rank" && rest != "project") {
		return 0, nil
	}
	if linksvc.EditsAll(by) {
		return 0, nil
	}
	var rank *int
	if rest == "rank" {
		n, err := httpapi.ReadRank(bytes.NewReader(body()))
		if err != nil {
			return http.StatusBadRequest, err
		}
		rank = &n
	}
	if err := s.linkService().MayEdit(by, id, rank); err != nil {
		return httpapi.StatusOf(err), err
	}
	return 0, nil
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
