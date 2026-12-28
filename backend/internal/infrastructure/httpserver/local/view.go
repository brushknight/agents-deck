package local

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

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
// set or clear it.
func viewRoutes(mux *http.ServeMux, need func(http.ResponseWriter) (Deps, bool), prefix string) {
	mux.HandleFunc("POST "+prefix+"/machines/view-password", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		if d.Node.Views == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, noViews)
			return
		}
		var b struct{ Password string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Password == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"password": "…"}`)
			return
		}
		err := d.Node.Views.SetPassword(viewBy(r), b.Password)
		switch {
		case errors.Is(err, viewpass.ErrTooShort), errors.Is(err, viewpass.ErrTooLong):
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			httpapi.WriteError(w, http.StatusInternalServerError, "the view password couldn't be kept: "+err.Error())
		default:
			httpapi.WriteJSON(w, http.StatusOK, d.Node.Views.Status())
		}
	})
	mux.HandleFunc("POST "+prefix+"/machines/view-password/clear", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		if d.Node.Views == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, noViews)
			return
		}
		if err := d.Node.Views.ClearPassword(viewBy(r)); err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, "the view password couldn't be cleared: "+err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, d.Node.Views.Status())
	})
	// Who views this machine now, and which machines are locked out after
	// wrong passwords.
	mux.HandleFunc("GET "+prefix+"/machines/views", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		views, locked := d.Node.Viewers()
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"views": views, "locked": locked})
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
