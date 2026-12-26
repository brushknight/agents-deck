// Package link holds the API's routes for the links between agents: the
// agent map's lines (GET /v1/links, PUT and DELETE /v1/links/{a}/{b}). A
// rank and a project are calls for an agent (handlers/agent). The link
// service (application/services/link) runs them, with the edit rule
// (domain/link): who may change what.
package link

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Routes puts the link routes on mux, sending on the bus b gives.
func Routes(mux *http.ServeMux, b func() *bus.Bus) {
	mux.HandleFunc("GET /v1/links", func(w http.ResponseWriter, r *http.Request) {
		ls, err := bus.Ask[linklist.LinkListQuery, []links.Pair](r.Context(), b(), linklist.LinkListQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"links": ls})
	})
	mux.HandleFunc("PUT /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Send(b(), w, r, linkset.LinkSetCommand{A: r.PathValue("a"), B: r.PathValue("b"), Caller: httpapi.Caller(r)})
	})
	mux.HandleFunc("DELETE /v1/links/{a}/{b}", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Send(b(), w, r, linkremove.LinkRemoveCommand{A: r.PathValue("a"), B: r.PathValue("b"), Caller: httpapi.Caller(r)})
	})
}
