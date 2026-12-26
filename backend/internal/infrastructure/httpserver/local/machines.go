package local

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// MachineRow is one line of `agentctl machines` (GET /local/machines).
type MachineRow struct {
	machines.State
	Address  string    `json:"address"`
	Joined   time.Time `json:"joined"`
	LastSeen time.Time `json:"lastSeen,omitzero"` // its last request here
	Scope    string    `json:"scope"`             // what it may do here
}

// OutboxRow is one machine's part of GET /local/outbox: its waiting calls,
// oldest first, and its recent answers, newest first.
type OutboxRow struct {
	Machine string            `json:"machine"`
	Waiting []machines.Call   `json:"waiting"`
	Answers []machines.Answer `json:"answers"`
}

// machinesRoutes: agentctl machines (join, invite, remove, leave) and its
// outbox.
func machinesRoutes(mux *http.ServeMux, deps func() Deps) {
	need := func(w http.ResponseWriter) (Deps, bool) {
		d := deps()
		if d.Node == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, "this machine isn't set up for a workspace (no network listener: deviceAddr is empty)")
			return d, false
		}
		return d, true
	}
	mux.HandleFunc("GET /local/machines", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		rows := []MachineRow{}
		states := map[string]machines.State{}
		for _, st := range d.Node.States() {
			states[st.Name] = st
		}
		for _, x := range d.Node.List() {
			row := MachineRow{State: states[x.Name], Address: x.Address, Joined: x.Joined, LastSeen: d.Node.LastSeen(x.Name)}
			row.Name = x.Name
			if dev, ok := d.Devices.Get(x.Name); ok {
				row.Scope = string(dev.Scope)
			}
			rows = append(rows, row)
		}
		// seen: decks on the LAN that aren't members (node/lan.go), to show only.
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": d.Node.Name, "machines": rows, "seen": d.Node.SeenOnLAN()})
	})
	mux.HandleFunc("POST /local/machines/invite", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		code, exp, err := d.Node.Invite()
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": d.Node.Name, "code": code, "expires": exp,
			"port": d.Node.DevicePort, "fingerprint": d.CA.Fingerprint()})
	})
	mux.HandleFunc("POST /local/machines/join", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Address, Code string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Address == "" || b.Code == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"address": "host[:port]", "code": "…"}`)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		x, err := d.Node.Join(ctx, b.Address, b.Code)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": x.Name, "address": x.Address, "scope": devices.NodeJoinScope})
	})
	mux.HandleFunc("POST /local/machines/remove", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Name == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"name": "…"}`)
			return
		}
		told, err := d.Node.Remove(r.Context(), b.Name)
		if err != nil {
			httpapi.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": b.Name, "told": told})
	})
	mux.HandleFunc("GET /local/outbox", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		rows := []OutboxRow{}
		for _, x := range d.Node.List() {
			rows = append(rows, OutboxRow{Machine: x.Name, Waiting: d.Node.Waiting(x.Name), Answers: d.Node.Answers(x.Name)})
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"outbox": rows})
	})
	mux.HandleFunc("POST /local/outbox/cancel", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Key string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Key == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"key": "…"}`)
			return
		}
		for _, x := range d.Node.List() {
			if d.Node.Cancel(x.Name, b.Key) {
				d.Audit.Log(devices.AuditEntry{Device: "local", Action: "cancel waiting call", Status: http.StatusNoContent, Detail: "for " + x.Name + ", key " + b.Key})
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		httpapi.WriteError(w, http.StatusNotFound, "no waiting call with that key (it went already, or was cancelled)")
	})
	mux.HandleFunc("POST /local/machines/leave", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		names, err := d.Node.Leave(r.Context())
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"left": names})
	})
}
