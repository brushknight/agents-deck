package local

import (
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionevent"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// VersionHeader carries the service's version on every answer over the
// socket, so agentctl can say when it and the service differ.
const VersionHeader = "Agents-Deck-Version"

// SocketDeps is what the unix socket needs from the service besides its
// /local routes' Deps.
type SocketDeps struct {
	// Admin serves the management API, /admin/v1 (nil: not served).
	Admin http.Handler
	// MCP serves /local/mcp (agentctl mcp over stdio), which still takes a
	// token.
	MCP http.HandlerFunc
	// Version is the service's version ("": no header).
	Version func() string
	// Audited serves a call as the caller this computer is (the socket's
	// Deps.Caller), with its audit line.
	Audited func(by access.Caller, h http.Handler) http.Handler
}

// Socket serves the unix socket: the API (routes) and the management API
// as this computer, the CLI's own calls (/local), and the hooks. A hook's
// event and a start from the CLI go on the bus to the socket's own
// controller (Deps.Controller).
func Socket(routes http.Handler, deps func() Deps, sd SocketDeps) http.Handler {
	by := deps().Caller
	mux := http.NewServeMux()
	mux.Handle("/v1/", sd.Audited(by, routes))
	if sd.Admin != nil {
		mux.Handle("/admin/v1/", sd.Audited(by, sd.Admin))
	}
	Mount(mux, deps)
	mux.HandleFunc("/local/mcp", sd.MCP) // agentctl mcp (stdio): still needs a token
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		_, err := bus.Send[sessionevent.SessionEventCommand, agentsvc.Unaudited](d.OnSocket(r.Context()), d.Bus(),
			sessionevent.SessionEventCommand{AgentID: r.URL.Query().Get("agent"), Body: body, Caller: d.Caller})
		if err != nil {
			SocketErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /statusline", func(w http.ResponseWriter, r *http.Request) {
		sl, ok := deps().Controller.(controller.StatusLiner)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err := sl.StatusLine(r.URL.Query().Get("dir"), body); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := sd.Version(); v != "" {
			w.Header().Set(VersionHeader, v)
		}
		mux.ServeHTTP(w, r)
	})
}
