package local

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// noViews says why this machine has no view password to set.
const noViews = "this machine can't be viewed from another one (it keeps no view password)"

// viewRoutes: this machine's view password, under prefix (/local for
// agentctl machines view-password, /admin/v1 for the Machines page). The
// password lets the other machines of the workspace view this one; without
// one, viewing is off. Both prefixes are on this computer only: the
// network listener serves neither, so no other machine, board or phone can
// reach them.
//
// A program on this computer can, and so can an agent here that a member
// of the workspace prompts from its own machine. So a password that is set
// is changed or cleared only with that password ("current"). The reset
// asks nothing, for an owner who forgot it; it is loud instead (it ends
// every view, lifts no lock, and the owner is told for a day).
func viewRoutes(mux *http.ServeMux, need func(http.ResponseWriter) (Deps, bool), prefix string) {
	// views is the service, or the answer that there is none.
	views := func(w http.ResponseWriter) (Deps, bool) {
		d, ok := need(w)
		if !ok {
			return d, false
		}
		if d.Node.Views == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, noViews)
			return d, false
		}
		return d, true
	}
	// answer writes what a change came to.
	answer := func(w http.ResponseWriter, d Deps, err error, couldnt string) {
		switch {
		case errors.Is(err, viewpass.ErrTooShort), errors.Is(err, viewpass.ErrTooLong):
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, viewsvc.ErrCurrent):
			httpapi.WriteError(w, http.StatusForbidden, err.Error())
		case errors.Is(err, viewsvc.ErrUnreadable):
			httpapi.WriteError(w, http.StatusConflict, err.Error())
		case err != nil:
			httpapi.WriteError(w, http.StatusInternalServerError, couldnt+": "+err.Error())
		default:
			httpapi.WriteJSON(w, http.StatusOK, d.Node.Views.Status())
		}
	}
	mux.HandleFunc("POST "+prefix+"/machines/view-password", func(w http.ResponseWriter, r *http.Request) {
		d, ok := views(w)
		if !ok {
			return
		}
		var b struct{ Password, Current string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Password == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"password": "…"}, with "current" when one is set`)
			return
		}
		answer(w, d, d.Node.Views.ChangePassword(viewBy(r), b.Current, b.Password), "the view password couldn't be kept")
	})
	mux.HandleFunc("POST "+prefix+"/machines/view-password/clear", func(w http.ResponseWriter, r *http.Request) {
		d, ok := views(w)
		if !ok {
			return
		}
		var b struct{ Current string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil && !errors.Is(err, io.EOF) {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"current": "…"}`)
			return
		}
		answer(w, d, d.Node.Views.ClearPassword(viewBy(r), b.Current), "the view password couldn't be cleared")
	})
	// The forgotten password: a new one without the current one.
	mux.HandleFunc("POST "+prefix+"/machines/view-password/reset", func(w http.ResponseWriter, r *http.Request) {
		d, ok := views(w)
		if !ok {
			return
		}
		var b struct{ Password string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Password == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"password": "…"}`)
			return
		}
		answer(w, d, d.Node.Views.ResetPassword(viewBy(r), b.Password), "the view password couldn't be kept")
	})
	// Who views this machine now, and which machines are locked out after
	// wrong passwords.
	mux.HandleFunc("GET "+prefix+"/machines/views", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		views, locked := d.Node.Viewers()
		// all: the count across machines. With "lockedUntil", no machine
		// can view this one until then.
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"views": views, "locked": locked, "all": d.Node.ViewGuard()})
	})
	mux.HandleFunc("POST "+prefix+"/machines/views/end", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		if d.Node.Views == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, noViews)
			return
		}
		var b struct{ Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil && !errors.Is(err, io.EOF) {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"name": "…"}, or {} for every machine`)
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"ended": d.Node.Views.End(viewBy(r), b.Name)})
	})
}

// viewBy is who a view password call is from, for the audit log: the
// caller the listener checked (web on the dashboard), else this computer.
func viewBy(r *http.Request) string {
	if by := httpapi.Caller(r).String(); by != "" {
		return by
	}
	return "local"
}
