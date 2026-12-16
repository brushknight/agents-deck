// Package httpserver is the HTTP adapter of the deck's API, /v1: each
// route reads its request, builds a command or query with the caller the
// listener checked, sends it on the bus and writes the answer, with its
// status from one error registry (httpapi.StatusOf). The handlers are in
// handlers/<entity>; what they share is in httpapi.
//
// The listeners, TLS, the device certificate check, the cookie session and
// the event stream are still in internal/server, which serves these routes.
package httpserver

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/agent"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/link"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/queue"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Deps is what the routes need from the deck.
type Deps struct {
	// Bus is the bus the routes send on, asked on every request.
	Bus func() *bus.Bus
	// KeepsPositions: the deck keeps map positions (PUT /v1/map/positions
	// reads its body only then).
	KeepsPositions func() bool
}

// AgentCalls are the API's calls for an agent (/v1/agents/{id}/<call>), by
// route: the calls the forward rule (domain/machine) lets go between
// machines. Their routes on the listeners and a call another machine sent
// both run them, so a body reads, a command goes on the bus and the answer
// comes back alike, whoever sent it.
var AgentCalls = func() map[string]httpapi.Call {
	m := map[string]httpapi.Call{}
	for _, calls := range []map[string]httpapi.Call{agent.Calls, queue.Calls} {
		for route, c := range calls {
			m[route] = c
		}
	}
	return m
}()

// Routes puts the API's routes on mux, every one for this machine, but
// GET /v1/events, which the server serves.
func Routes(mux *http.ServeMux, d Deps) {
	deck.Routes(mux, d.Bus)
	link.Routes(mux, d.Bus)
	agentmap.Routes(mux, d.Bus, d.KeepsPositions)
	machine.Routes(mux, d.Bus)
	for route, call := range AgentCalls {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) { httpapi.Serve(call, d.Bus(), w, r) })
	}
}
