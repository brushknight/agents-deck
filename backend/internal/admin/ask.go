package admin

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
)

// ask asks a query on the management API's bus, as send sends a command.
// A refusal, the bus's or the service's, is answered here (a refusal by
// the bus is audited there); ok says the caller writes the result.
func ask[M bus.Message, R any](a *Admin, w http.ResponseWriter, r *http.Request, m M) (R, bool) {
	res, err := bus.Ask[M, R](r.Context(), a.queries(), m)
	if err != nil {
		writeCommandErr(w, err)
		return res, false
	}
	return res, true
}
