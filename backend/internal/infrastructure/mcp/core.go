package mcp

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Core is what MCP needs from the deck's core: the bus, the read model, the
// audit lines the web API writes for the routes a tool stands for, and the
// calls for another machine's agents. The HTTP server's core implements it
// (httpserver/server.Server); MCP doesn't import it, and the composition
// root (internal/app) puts the two together.
type Core interface {
	// Commands is the deck's bus.
	Commands() *bus.Bus
	// DeckModel is the deck's read model.
	DeckModel() *readdeck.Model
	// LockWait is how long a command waits for an agent another action
	// holds, before it is answered busy.
	LockWait() time.Duration
	// LogCall writes the audit line of a call as the API writes it.
	LogCall(who, method, path string, code int, note string)
	// AuditRefused writes the line of a call refused for its scope.
	AuditRefused(d devices.Device, method, path string, need devices.Scope)
	// RemoteAgent: path is a call for another machine's agent (id, the
	// rest of the path after it).
	RemoteAgent(path string) (id, rest string, ok bool)
	// RemoteCall sends who's call for another machine's agent id there,
	// with the API's audit lines, and gives that machine's answer.
	RemoteCall(who devices.Device, method, path, id, rest string, raw []byte) (int, []byte)
	// QueueHeldWhy is why an agent's queued prompts are held ("": they
	// aren't).
	QueueHeldWhy(id string) string
	// Need is the scope the API reads from a route's method and path.
	Need(method, path string) devices.Scope
}

// Deps are the deck's parts MCP reads, as they are when a call comes in.
type Deps struct {
	Store    *store.Store
	Devices  *devices.Registry
	Tokens   *devices.Tokens // nil: MCP is off
	Projects controller.ProjectBook
	Queue    *queue.Queue // nil: queueing is off
	Ctl      controller.Controller
}

// Server is the deck as an MCP server, over Core and Deps.
type Server struct {
	Core
	Deps func() Deps
}

// d is the deck's parts now.
func (s *Server) d() Deps { return s.Deps() }

// deviceCaller is the token or device that called, with its scope.
func deviceCaller(d devices.Device) access.Caller { return d.Caller() }
