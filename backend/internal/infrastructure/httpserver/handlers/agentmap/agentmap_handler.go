// Package agentmap holds the API's routes for the agent map: GET /v1/map
// and PUT /v1/map/positions.
package agentmap

import (
	"encoding/json"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/mapmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Routes puts the map's routes on mux, sending on the bus b gives. keeps
// says whether the deck keeps map positions: a deck that keeps none
// refuses any body (the service says so), so it isn't read.
func Routes(mux *http.ServeMux, b func() *bus.Bus, keeps func() bool) {
	// GET /v1/map, the agent map as the caller sees it. It never saves: an
	// agent gets its spot when it joins the deck (the map service's Follow).
	mux.HandleFunc("GET /v1/map", func(w http.ResponseWriter, r *http.Request) {
		m, err := bus.Ask[mapget.MapGetQuery, agentmap.Map](r.Context(), b(), mapget.MapGetQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, m)
	})
	// PUT /v1/map/positions, the tiles that moved, the zoom and centre, or
	// Tidy up. It never touches the links or the agents.
	mux.HandleFunc("PUT /v1/map/positions", func(w http.ResponseWriter, r *http.Request) {
		var m agentmap.Move
		if keeps() {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, httpapi.MaxPositionsBytes))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&m); err != nil {
				httpapi.WriteError(w, http.StatusBadRequest, "bad body: "+err.Error())
				return
			}
		}
		httpapi.Send(b(), w, r, mapmove.MapMoveCommand{Move: m, Caller: httpapi.Caller(r)})
	})
}
