// Package machine holds the API's route for the workspace's machines
// (multi-node): GET /v1/machines.
package machine

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/machinelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Routes puts the machines' route on mux, asking on the bus b gives.
func Routes(mux *http.ServeMux, b func() *bus.Bus) {
	mux.HandleFunc("GET /v1/machines", func(w http.ResponseWriter, r *http.Request) {
		ms, err := bus.Ask[machinelist.MachineListQuery, []machines.State](r.Context(), b(), machinelist.MachineListQuery{Caller: httpapi.Caller(r)})
		if err != nil {
			httpapi.Act(w, err)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"machines": ms})
	})
}
