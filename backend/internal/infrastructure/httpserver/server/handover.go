package server

// Handing an agent over between the machines of a workspace (multi-node,
// domain/handover): the agent service runs it (agentsvc.Moves); this is
// what it works on here. The calls between the two machines are NodeCalls
// over the link: no listener takes them, and the management API's
// handover (this computer only) starts one.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/gitwork"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/sessionfiles"
)

// Moves is this machine's handovers, over what it has now; nil parts
// (no Mover) where the controller can't (the demo).
func (s *Server) Moves() *agentsvc.Moves {
	s.movesOnce.Do(func() { s.moves = agentsvc.NewMoves(s.moveParts) })
	return s.moves
}

// moveParts is what a handover works on here.
func (s *Server) moveParts() agentsvc.MoveParts {
	p := agentsvc.MoveParts{Files: sessionfiles.Files{}, Work: s.Git, Now: time.Now}
	if p.Work == nil {
		p.Work = gitwork.Git{}
	}
	p.Mover, _ = s.Ctl.(controller.Mover)
	if s.Node != nil {
		p.Remote = s.actOn
		if s.Node.Dir != "" {
			p.Away = s.handedAway()
		}
	}
	p.Folder = func(name string) string {
		if s.Projects == nil {
			return ""
		}
		for _, pr := range s.Projects.ListProjects() {
			if pr.Name == name && len(pr.Folders) > 0 {
				return pr.Folders[0]
			}
		}
		return ""
	}
	p.Project = func(folder string) string {
		if s.Projects == nil {
			return ""
		}
		for _, pr := range s.Projects.ListProjects() {
			if slices.Contains(pr.Folders, folder) {
				return pr.Name
			}
		}
		return ""
	}
	return p
}

// handedAway is the sessions this machine handed over, in
// handed-away.json in its data folder.
func (s *Server) handedAway() *awayFile {
	s.awayOnce.Do(func() { s.away = &awayFile{path: filepath.Join(s.Node.Dir, "handed-away.json")} })
	return s.away
}

// awayFile keeps sessions handed over (agentsvc.HandedAway): at most
// awayMax, each for awayFor.
type awayFile struct {
	path string
	mu   sync.Mutex
}

const (
	awayMax = 500
	awayFor = 90 * 24 * time.Hour
)

// load reads the file by the careful rule (filestore.Load): one that
// doesn't parse is set aside and the list starts empty; ok false when it
// can't be read now, and then it isn't saved over.
func (a *awayFile) load() (m map[string]time.Time, ok bool) {
	m = map[string]time.Time{}
	if o, err := filestore.Load(a.path, &m); o == filestore.NotNow {
		log.Printf("handover: %s can't be read now, so it is left as it is: %v", filepath.Base(a.path), err)
		return map[string]time.Time{}, false
	}
	if m == nil {
		m = map[string]time.Time{} // a file holding null
	}
	for k, t := range m {
		if time.Since(t) > awayFor {
			delete(m, k)
		}
	}
	return m, true
}

func (a *awayFile) save(m map[string]time.Time) {
	for len(m) > awayMax { // the oldest go first
		var old string
		for k, t := range m {
			if old == "" || t.Before(m[old]) {
				old = k
			}
		}
		delete(m, old)
	}
	if err := filestore.WriteJSON(a.path, m); err != nil {
		log.Printf("handover: %s not kept: %v", filepath.Base(a.path), err)
	}
}

// awayKey is an entry's key: the session and the machine it went to.
func awayKey(session, machine string) string { return session + " " + machine }

func (a *awayFile) Mark(session, machine string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, ok := a.load()
	if !ok {
		return
	}
	m[awayKey(session, machine)] = time.Now()
	a.save(m)
}

func (a *awayFile) Was(session, machine string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, _ := a.load()
	_, ok := m[awayKey(session, machine)]
	return ok
}

func (a *awayFile) Clear(session string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, ok := a.load()
	if !ok {
		return
	}
	n := len(m)
	for k := range m {
		if strings.HasPrefix(k, session+" ") {
			delete(m, k)
		}
	}
	if len(m) != n {
		a.save(m)
	}
}

// actOn sends a NodeCall for another machine's agent there, and writes
// the forward's audit line here.
func (s *Server) actOn(ctx context.Context, by access.Caller, id, rest string, body []byte) (string, int, []byte, error) {
	machine, a, err := s.machineService().ActOn(ctx, by, id, rest, body)
	if s.Audit != nil && rest != "handover/read" { // one line per handover step, not per part of a file
		s.Audit.Log(auditForward(by, "POST", "/v1/agents/"+id+"/"+rest, machine, a.Code, err))
	}
	return machine, a.Code, a.Body, err
}

// handoverCall answers a handover NodeCall: the bus command for it, the
// answer as JSON.
func handoverCall(route string) (httpapi.Call, bool) {
	switch route {
	case agenthandover.ExportCommand{}.Name():
		return func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
			var in struct {
				Force bool `json:"force"`
			}
			if !readSmall(body, &in) {
				return httpapi.BadBody(`a handover's body is {"force": true|false}`)
			}
			m, err := bus.Send[agenthandover.ExportCommand, handover.Manifest](ctx, b, agenthandover.ExportCommand{AgentID: id, Force: in.Force, Caller: by})
			if err != nil {
				return httpapi.Acted(err)
			}
			return httpapi.Answer{Code: http.StatusOK, Body: m, Note: "handing over its conversation"}
		}, true
	case agenthandover.ReadCommand{}.Name():
		return func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
			var in struct {
				File   int   `json:"file"`
				Offset int64 `json:"offset"`
			}
			if !readSmall(body, &in) {
				return httpapi.BadBody(`a read's body is {"file": n, "offset": n}`)
			}
			ch, err := bus.Send[agenthandover.ReadCommand, agentsvc.Chunk](ctx, b, agenthandover.ReadCommand{AgentID: id, File: in.File, Offset: in.Offset, Caller: by})
			if err != nil {
				return httpapi.Acted(err)
			}
			return httpapi.Answer{Code: http.StatusOK, Body: ch}
		}, true
	case agenthandover.DoneCommand{}.Name():
		return func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
			var in struct {
				To, ID string
				Cancel bool
			}
			if !readSmall(body, &in) {
				return httpapi.BadBody(`a done's body is {"id": "..."} or {"cancel": true}`)
			}
			_, err := bus.Send[agenthandover.DoneCommand, struct{}](ctx, b, agenthandover.DoneCommand{AgentID: id, To: in.To, ID: in.ID, Cancel: in.Cancel, Caller: by})
			if err != nil {
				return httpapi.Acted(err)
			}
			if in.Cancel {
				return httpapi.Answer{Code: http.StatusNoContent, Note: "the handover failed there; it stays here, ended"}
			}
			return httpapi.Answer{Code: http.StatusNoContent, Note: "handed over; off this deck"}
		}, true
	}
	return nil, false
}

// readSmall reads a JSON body of at most 4 KB into v; an empty one is {}.
func readSmall(body io.Reader, v any) bool {
	raw, _ := io.ReadAll(io.LimitReader(body, 4<<10+1))
	if len(raw) > 4<<10 {
		return false
	}
	return len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, v) == nil
}
