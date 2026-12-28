package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// Viewing another machine of the workspace from this machine's dashboard:
// its deck, agents and settings, as it sees them, after its view password
// (docs/protocol.md, "Viewing another machine"). The dashboard sends the
// password here once, over 127.0.0.1; this service makes a proof from it
// for the other machine and keeps only the view's token, in memory.
//
// These three calls are for the dashboard only. The unix socket, where
// every local process and agent can ask, gets 404: a view someone opened
// in the browser is not there for a script to read.

// Viewer opens, reads and leaves this machine's views of other machines
// (node.Manager).
type Viewer interface {
	OpenView(ctx context.Context, machine, password, by string) (node.ViewOpen, error)
	ReadView(ctx context.Context, machine, what string) ([]byte, error)
	CloseView(ctx context.Context, machine, by string) bool
}

// viewer is the Viewer for a call from the dashboard; false, with the
// answer written, for any other caller or a machine in no workspace.
func (a *Admin) viewer(w http.ResponseWriter, r *http.Request) (Viewer, string, bool) {
	by := a.caller(r)
	if by.Kind != access.KindWeb {
		writeErr(w, http.StatusNotFound, "only the dashboard on this computer views another machine")
		return nil, "", false
	}
	var v Viewer
	if a.Views != nil {
		v = a.Views()
	}
	if v == nil {
		writeErr(w, http.StatusNotImplemented, "this machine is in no workspace")
		return nil, "", false
	}
	return v, by.String(), true
}

// viewStatus is the status the dashboard gets for each reason a view call
// didn't work. Never 401: on the dashboard that means its own session
// ended.
var viewStatus = map[string]int{
	node.ViewWrong:   http.StatusForbidden,
	node.ViewLocked:  http.StatusTooManyRequests,
	node.ViewOff:     http.StatusConflict,
	node.ViewAway:    http.StatusServiceUnavailable,
	node.ViewEnded:   http.StatusGone,
	node.ViewOld:     http.StatusConflict,
	node.ViewNoRead:  http.StatusBadRequest,
	node.ViewRefused: http.StatusBadGateway,
}

func writeViewErr(w http.ResponseWriter, err error) {
	var ve *node.ViewError
	if !errors.As(err, &ve) {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	body := map[string]any{"error": ve.Message, "reason": ve.Reason}
	switch ve.Reason {
	case node.ViewWrong:
		body["left"] = ve.Left
	case node.ViewLocked:
		body["retryAfter"] = ve.RetryAfter
		if !ve.Until.IsZero() {
			body["until"] = ve.Until.UTC()
		}
		if ve.All {
			body["all"] = true // every machine is locked out there, not this one alone
		}
	case node.ViewEnded:
		body["why"] = ve.Why
	}
	writeJSON(w, viewStatus[ve.Reason], body)
}

// viewOpen: POST /admin/v1/machines/{name}/view {"password"}.
func (a *Admin) viewOpen(w http.ResponseWriter, r *http.Request) {
	v, by, ok := a.viewer(w, r)
	if !ok {
		return
	}
	var b struct{ Password string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Password == "" {
		writeErr(w, http.StatusBadRequest, `body must be {"password": "…"}`)
		return
	}
	o, err := v.OpenView(r.Context(), r.PathValue("name"), b.Password, by)
	if err != nil {
		writeViewErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

// viewRead: GET /admin/v1/machines/{name}/view/{what}.
func (a *Admin) viewRead(w http.ResponseWriter, r *http.Request) {
	v, _, ok := a.viewer(w, r)
	if !ok {
		return
	}
	body, err := v.ReadView(r.Context(), r.PathValue("name"), r.PathValue("what"))
	if err != nil {
		writeViewErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// viewLeave: POST /admin/v1/machines/{name}/view/leave.
func (a *Admin) viewLeave(w http.ResponseWriter, r *http.Request) {
	v, by, ok := a.viewer(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"left": v.CloseView(r.Context(), r.PathValue("name"), by)})
}
