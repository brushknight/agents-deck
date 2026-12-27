// Package results holds the API's routes for what an agent left, on
// whichever machine it runs: GET /v1/agents/{id}/result (its folder's git
// state and its last answer), .../result/diff (the changes against the
// last commit) and .../result/file?path= (one file from its folder, to
// copy to the machine you are on). The results service
// (application/services/results) reads them.
package results

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultdiff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/resultget"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Routes puts the results routes on mux, asking on the bus b gives.
func Routes(mux *http.ServeMux, b func() *bus.Bus) {
	mux.HandleFunc("GET /v1/agents/{id}/result", func(w http.ResponseWriter, r *http.Request) {
		s, err := bus.Ask[resultget.ResultGetQuery, results.Summary](r.Context(), b(), resultget.ResultGetQuery{AgentID: r.PathValue("id"), Caller: httpapi.Caller(r)})
		answer(w, s, err)
	})
	mux.HandleFunc("GET /v1/agents/{id}/result/diff", func(w http.ResponseWriter, r *http.Request) {
		d, err := bus.Ask[resultdiff.ResultDiffQuery, results.Diff](r.Context(), b(), resultdiff.ResultDiffQuery{AgentID: r.PathValue("id"), Caller: httpapi.Caller(r)})
		answer(w, d, err)
	})
	mux.HandleFunc("GET /v1/agents/{id}/result/file", func(w http.ResponseWriter, r *http.Request) {
		f, err := bus.Ask[resultfile.ResultFileQuery, results.File](r.Context(), b(), resultfile.ResultFileQuery{AgentID: r.PathValue("id"), Path: r.URL.Query().Get("path"), Caller: httpapi.Caller(r)})
		answer(w, f, err)
	})
}

func answer(w http.ResponseWriter, v any, err error) {
	if err != nil {
		httpapi.Act(w, err)
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, v)
}
