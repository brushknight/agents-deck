package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	readmap "github.com/brushknight/agents-deck/backend/internal/application/readmodel/agentmap"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	mapsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agentmap"
	linksvc "github.com/brushknight/agents-deck/backend/internal/application/services/link"
	machinesvc "github.com/brushknight/agents-deck/backend/internal/application/services/machine"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	resultsvc "github.com/brushknight/agents-deck/backend/internal/application/services/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Commands is the bus the API sends its commands through, with the agent
// commands on it. Its agent locks are the controller's when it has them
// (the live daemon), so a command and a prompt or a restart take turns.
func (s *Server) Commands() *bus.Bus {
	s.busOnce.Do(func() {
		var locks *agentlock.Locks // nil: the bus's own
		if c, ok := s.Ctl.(controller.Locker); ok {
			locks = c.Locks()
		}
		s.bus = bus.New(locks, busAudit{s}, busTraffic{s})
		if s.Ctl != nil {
			agentsvc.Register(s.bus, agentsvc.NewService(s.Ctl))
		}
		agentsvc.RegisterDeck(s.bus, agentsvc.NewDeck(s.deckParts))
		queuesvc.Register(s.bus, s.queueService())
		readdeck.Register(s.bus, s.DeckModel())
		linksvc.Register(s.bus, s.linkService())
		readmap.Register(s.bus, s.mapModel())
		mapsvc.Register(s.bus, s.MapService())
		agentsvc.RegisterStarts(s.bus, agentsvc.NewStarts(s.startParts))
		agentsvc.RegisterSocket(s.bus, agentsvc.NewSocket(socketOf))
		projectsvc.Register(s.bus, projectsvc.NewService(func() controller.ProjectBook { return s.Projects }))
		machinesvc.Register(s.bus, s.machineService())
		resultsvc.Register(s.bus, s.resultsService())
		agentsvc.RegisterMoveCalls(s.bus, s.Moves())
	})
	return s.bus
}

// linkService runs the links, ranks and projects.
func (s *Server) linkService() *linksvc.Service {
	return linksvc.NewService(func() linksvc.Parts {
		return linksvc.Parts{
			Store:       s.Store,
			Deck:        s.DeckModel(),
			Links:       s.Links,
			FindProject: s.findProject,
			Agents: func(by access.Caller) []model.Agent { // as GET /v1/state gives them to by
				viewer := by.String()
				if viewer == "" {
					viewer = "local"
				}
				d := s.DeckModel()
				return d.View(d.Snapshot(), viewer).Agents
			},
			Now: time.Now,
		}
	})
}

// startParts is what start and restart work on: what the controller can do,
// and the project list.
func (s *Server) startParts() agentsvc.StartParts {
	p := agentsvc.StartParts{Projects: s.Projects, Machines: s.machinesPart(), Placement: s.Placement}
	if s.Node != nil {
		p.Load = s.agentsOn
	}
	p.Starter, _ = s.Ctl.(controller.Starter)
	if p.Starter != nil {
		p.First = s.firstLater
	}
	p.Restarter, _ = s.Ctl.(controller.Restarter)
	p.RestartOn = s.RestartOn()
	return p
}

// deckParts is what the deck's own commands work on: the store, hats and
// pets, the magic trick's state, and what the controller can do.
func (s *Server) deckParts() agentsvc.DeckParts {
	p := agentsvc.DeckParts{Store: s.Store, Magic: heldStash{s}, Machines: s.machinesPart()}
	if s.Hats != nil { // a nil book is no hats, not a book that fails
		p.Hats = s.Hats
	}
	if s.Pets != nil {
		p.Pets = s.Pets
	}
	p.Live, _ = s.Ctl.(controller.Watcher)
	p.Restore, _ = s.Ctl.(controller.Restorer)
	p.Handoff, _ = s.Ctl.(controller.Handoffer)
	return p
}

// dispatchWait is how long a command from a Deck Link board, another
// machine, MCP or Telegram waits for an agent another action holds, before
// it is answered 409 "busy". Requests on the listeners wait until the
// request ends. Tests shorten it.
var dispatchWait = 10 * time.Second

// ---- who asks ------------------------------------------------------------------

// checked is the caller the listener checked. A request no listener checked
// has no scope, so the bus refuses its commands.
func checked(r *http.Request) access.Caller { return httpapi.Caller(r) }

// deviceCaller is a device or token on the network side (the TLS listener,
// Deck Link, MCP, Telegram, another machine), with its scope.
func deviceCaller(d devices.Device) access.Caller { return d.Caller() }

// ---- audit and traffic for the bus ------------------------------------------

// fromHTTP: the request went through audited, which writes the audit line
// and records traffic with its HTTP status (or another place that writes
// it marked ctx, httpapi.WithAudited). The bus then leaves both to it, so
// each command keeps one line.
func fromHTTP(ctx context.Context) bool { return bus.Audited(ctx) }

// busAudit writes the audit line for a command that didn't come through
// the HTTP API.
type busAudit struct{ s *Server }

func (a busAudit) Command(ctx context.Context, by access.Caller, action string, err error) {
	if fromHTTP(ctx) || a.s.Audit == nil {
		return
	}
	e := devices.AuditEntry{Device: by.String(), Action: action, Status: httpapi.StatusOf(err)}
	var refused *bus.RefusedError
	switch {
	case errors.As(err, &refused) && !refused.LocalOnly:
		// The same words as a refusal at a listener (AuditRefused).
		e.Detail = "refused: " + string(refused.By.Scope) + ", needs " + string(refused.Need)
	case err != nil:
		e.Detail = err.Error()
	}
	a.s.Audit.Log(e)
}

// Line writes a line a command words itself (start, restart, projects).
func (a busAudit) Line(ctx context.Context, by access.Caller, l bus.Line) {
	if fromHTTP(ctx) || a.s.Audit == nil {
		return
	}
	a.s.Audit.Log(devices.AuditEntry{Device: by.String(), Action: l.Action, Status: l.Status, Detail: l.Detail})
}

// busTraffic records a command that went through, when it didn't come
// through the HTTP API.
type busTraffic struct{ s *Server }

func (t busTraffic) Command(ctx context.Context, by access.Caller, action string) {
	if fromHTTP(ctx) {
		return
	}
	method, path, _ := strings.Cut(action, " ")
	t.s.RecordTraffic(by.String(), trafficTo(method, path))
}

// Agent records a call to agent id that didn't come through the HTTP API.
func (t busTraffic) Agent(ctx context.Context, by access.Caller, id string) {
	if fromHTTP(ctx) {
		return
	}
	t.s.RecordTraffic(by.String(), id)
}

// LockWait is dispatchWait: how long a command from a transport with no
// client to end it waits for an agent another action holds (MCP's Core).
func (s *Server) LockWait() time.Duration { return dispatchWait }

// agentsOn is how many agents run on each machine of the workspace, as
// this deck knows them (its own under its name): a new agent of a project
// goes to the one with the fewest when no rule picks another.
func (s *Server) agentsOn() map[string]int {
	self := s.machineService().Self()
	n := map[string]int{}
	for _, a := range s.DeckModel().Snapshot().Agents {
		if a.Status == model.Exited || a.Lost {
			continue
		}
		m := a.Machine
		if m == "" {
			m = self
		}
		n[m]++
	}
	return n
}
