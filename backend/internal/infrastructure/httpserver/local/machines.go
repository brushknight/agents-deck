package local

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// MachineRow is one line of `agentctl machines` (GET /local/machines).
type MachineRow struct {
	machines.State
	Address  string    `json:"address"`
	Joined   time.Time `json:"joined"`
	LastSeen time.Time `json:"lastSeen,omitzero"` // its last request here
	Scope    string    `json:"scope"`             // what it may do here
	node.MemberNote
}

// MemberRow is a member of the workspace this machine isn't linked with
// yet (GET /local/machines "members"). State: "joining" (this machine holds
// an introduction token for it and joins it when it can be reached),
// "expected" (it was introduced here and joins when it can), or "member"
// (another member's list has it; no introduction is under way here).
type MemberRow struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	By      string `json:"by,omitempty"`      // who introduced it ("joining", "expected")
	AddedBy string `json:"addedBy,omitempty"` // whose record this machine holds
	// Returned: each time it came back with another CA after it was
	// removed, on its introducer's word; Conflicts: records refused for
	// naming another CA for it; the newest five of each (node.MemberNote).
	node.MemberNote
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
		notes := shownNotes(d.Node)
		for _, x := range d.Node.List() {
			row := MachineRow{State: states[x.Name], Address: x.Address, Joined: x.Joined, LastSeen: d.Node.LastSeen(x.Name), MemberNote: notes[x.Name]}
			row.Name = x.Name
			if dev, ok := d.Devices.Get(x.Name); ok {
				row.Scope = string(dev.Scope)
			}
			rows = append(rows, row)
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": d.Node.Name, "machines": rows, "members": memberRows(d.Node)})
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
	mux.HandleFunc("POST /local/machines/resolve", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Name, CA string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Name == "" || b.CA == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"name": "…", "ca": "<CA fingerprint>"}`)
			return
		}
		if err := d.Node.Resolve(b.Name, b.CA); err != nil {
			httpapi.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": b.Name, "ca": b.CA})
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

// memberRows is every member this machine isn't linked with yet, by name.
func memberRows(n *node.Manager) []MemberRow {
	linked := map[string]bool{n.Name: true}
	for _, x := range n.List() {
		linked[x.Name] = true
	}
	rows := map[string]MemberRow{}
	for _, r := range n.Members() {
		if !linked[r.Name] {
			rows[r.Name] = MemberRow{Name: r.Name, State: "member", AddedBy: r.AddedBy}
		}
	}
	joining, expecting := n.Introductions()
	for _, e := range expecting {
		if !linked[e.Name] {
			row := rows[e.Name]
			row.Name, row.State, row.By = e.Name, "expected", e.By
			rows[e.Name] = row
		}
	}
	for _, j := range joining {
		if !linked[j.Name] {
			row := rows[j.Name]
			row.Name, row.State, row.By = j.Name, "joining", j.By
			rows[j.Name] = row
		}
	}
	notes := shownNotes(n)
	out := make([]MemberRow, 0, len(rows))
	for _, r := range rows {
		r.MemberNote = notes[r.Name]
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// shownNotes is the notes on the members as GET /local/machines shows
// them: without the refused records kept for agentctl machines resolve.
func shownNotes(n *node.Manager) map[string]node.MemberNote {
	notes := n.Notes()
	for k, v := range notes {
		for i := range v.Conflicts {
			v.Conflicts[i].Record = nil
		}
		notes[k] = v
	}
	return notes
}
