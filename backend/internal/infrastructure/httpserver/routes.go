// Package httpserver is the HTTP adapter of the deck's API, /v1: each
// route reads its request, builds a command or query with the caller the
// listener checked, sends it on the bus and writes the answer, with its
// status from one error registry (httpapi.StatusOf). The handlers are in
// handlers/<entity>, the event stream among them; what they share is in
// httpapi. A call for another machine's agent goes there (Forwarding), a
// new device pairs (Pair), and the unix socket has its own routes, /local
// (local).
//
// The three listeners are here too (listen.go): the unix socket (Socket,
// in local), the dashboard on 127.0.0.1 behind its cookie session
// (Dashboard, session.go) and the network listener, TLS 1.3 with a device
// certificate checked in the handshake (Device, TLSConfig). Each serves the
// routes as the caller it checked (checked.go). internal/infrastructure/httpserver/server still
// builds their Deps from the service's parts.
package httpserver

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/agent"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/events"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/link"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/queue"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
)

// Deps is what the routes need from the deck.
type Deps struct {
	// Bus is the bus the routes send on, asked on every request.
	Bus func() *bus.Bus
	// KeepsPositions: the deck keeps map positions (PUT /v1/map/positions
	// reads its body only then).
	KeepsPositions func() bool
	// Notifier is the deck's notifier GET /v1/events listens on, and
	// Topics the topics on it that have a source, both asked per stream.
	Notifier func() notifier.Notifier
	Topics   func() Topics
}

// Topics are the notifier's topics with a source on this deck (events.Topics).
type Topics = events.Topics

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

// Routes puts the API's routes on mux, every one for this machine:
// nothing here sends a call on to another machine (Forwarding does).
func Routes(mux *http.ServeMux, d Deps) {
	events.Routes(mux, events.Deps{Bus: d.Bus, Notifier: d.Notifier, Topics: d.Topics})
	deck.Routes(mux, d.Bus)
	link.Routes(mux, d.Bus)
	agentmap.Routes(mux, d.Bus, d.KeepsPositions)
	machine.Routes(mux, d.Bus)
	for route, call := range AgentCalls {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) { httpapi.Serve(call, d.Bus(), w, r) })
	}
}

// Remote is what forwarding needs from the deck (machine.Remote).
type Remote = machine.Remote

// Forwarding serves a call for another machine's agent (<id>@<tag>) by
// sending it there, and every other call with next.
func Forwarding(next http.Handler, rm Remote) http.Handler { return machine.Forwarding(next, rm) }

// Pairing is what POST /v1/pair needs from the deck (device.Pairing).
type Pairing = device.Pairing

// Pair serves POST /v1/pair, which the network listener serves without a
// certificate: a one-time code and a key become a paired device.
func Pair(p Pairing) http.HandlerFunc { return device.Pair(p) }

// The unix socket's own routes (local): what they need, and the shapes
// agentctl reads and sends.
type (
	LocalDeps  = local.Deps
	ConfigEdit = local.ConfigEdit
	Bundle     = local.Bundle
	MachineRow = local.MachineRow
	OutboxRow  = local.OutboxRow
)

// SocketDeps is what the unix socket needs besides its /local routes'
// (local.SocketDeps).
type SocketDeps = local.SocketDeps

// VersionHeader carries the service's version on every answer over the
// unix socket.
const VersionHeader = local.VersionHeader

// Socket serves the unix socket: the API's routes and the management API
// as this computer, its own routes (/local), MCP over stdio and the hooks
// (local.Socket).
func Socket(routes http.Handler, deps func() LocalDeps, sd SocketDeps) http.Handler {
	return local.Socket(routes, deps, sd)
}

// SocketErr answers a call on the unix socket that failed (local.SocketErr).
func SocketErr(w http.ResponseWriter, err error) { local.SocketErr(w, err) }
