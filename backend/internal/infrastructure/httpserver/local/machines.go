package local

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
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
	// CAFingerprint: the CA this machine is linked with it under, so a
	// dispute (a code join is allowed while one lasts) shows both CAs.
	CAFingerprint string `json:"caFingerprint,omitempty"`
	// View: whether it can be viewed from here: "on" (it has a view
	// password), "off" (it has none), "old" (its version is from before
	// viewing); absent until it answered a hello. Viewing: this machine's
	// open view of it, if any. Both are here and not in machines.State,
	// which the web API and Deck Link share.
	View    string         `json:"view,omitempty"`
	Viewing *node.ViewOpen `json:"viewing,omitempty"`
	// Held: it is cut off here because the machine that introduced it was
	// removed, until an admin here confirms it (absent: it isn't).
	Held *node.Held `json:"held,omitempty"`
	node.MemberNote
}

// Removed is who removed this machine from its workspace, and when (GET
// /local/machines "removed").
type Removed struct {
	By string    `json:"by"`
	At time.Time `json:"at,omitzero"`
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
	// CAFingerprint: the CA in the record this machine holds for it, so a
	// dispute can show both CAs beside the one in Conflicts.
	CAFingerprint string `json:"caFingerprint,omitempty"`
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

// noWorkspace says why this machine can't be in a workspace.
const noWorkspace = "this machine isn't set up for a workspace (no network listener: deviceAddr is empty)"

// MachinesRoutes: agentctl machines (join, invite, remove, leave, check)
// and its outbox, under prefix: /local on the unix socket, and /admin/v1
// for the dashboard's Machines page (on the unix socket and 127.0.0.1,
// never on the network listener). The same handlers answer both, but for
// GET machines without a workspace: 501 under /local (agentctl says why),
// {"enabled": false, "why"} under /admin/v1 (the page says why).
func MachinesRoutes(mux *http.ServeMux, deps func() Deps, prefix string) {
	need := func(w http.ResponseWriter) (Deps, bool) {
		d := deps()
		if d.Node == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, noWorkspace)
			return d, false
		}
		return d, true
	}
	mux.HandleFunc("GET "+prefix+"/machines", func(w http.ResponseWriter, r *http.Request) {
		if prefix != "/local" && deps().Node == nil {
			httpapi.WriteJSON(w, http.StatusOK, map[string]any{"enabled": false, "why": noWorkspace})
			return
		}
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
			row.Name, row.CAFingerprint, row.Held = x.Name, x.CAFingerprint, x.Held
			row.View = d.Node.CanView(x.Name)
			if v, ok := d.Node.Viewing(x.Name); ok {
				row.Viewing = &v
			}
			if dev, ok := d.Devices.Get(x.Name); ok {
				row.Scope = string(dev.Scope)
			}
			rows = append(rows, row)
		}
		// color: this machine's own (0 without other machines); each row has
		// its own. seen: decks on the LAN that aren't members (node/lan.go),
		// to show only. words: what the screens say for a machine that can't
		// be reached (node.AwayWord), so no screen writes it itself.
		// version and fingerprint: this machine's, to compare with the rows
		// and with what another machine pinned for it.
		// viewPassword: whether the other machines can view this one (a
		// view password is set here), and since when.
		// removed: who removed this machine from its workspace and when,
		// from the removal record it took; absent when it wasn't, or joined
		// a workspace since.
		out := map[string]any{"enabled": true, "name": d.Node.Name, "color": d.Node.Color(), "machines": rows,
			"version": d.Node.Version, "fingerprint": d.CA.Fingerprint(),
			"members": memberRows(d.Node), "seen": d.Node.SeenOnLAN(), "words": map[string]string{"away": node.AwayWord}}
		if d.Node.Views != nil {
			out["viewPassword"] = d.Node.Views.Status()
		}
		if by, at := d.Node.RemovedBy(); by != "" {
			out["removed"] = Removed{By: by, At: at}
		}
		httpapi.WriteJSON(w, http.StatusOK, out)
	})
	viewRoutes(mux, need, prefix)
	mux.HandleFunc("POST "+prefix+"/machines/check", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Address, Code string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Address == "" || b.Code == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"address": "host[:port]", "code": "…"}`)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		c, err := d.Node.Check(ctx, b.Address, b.Code)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, c)
	})
	mux.HandleFunc("POST "+prefix+"/machines/invite", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		code, exp, err := d.Node.Invite()
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		addresses := []string{} // where the new machine can reach this one (as said in every hello)
		if d.Node.Announce != nil {
			addresses = append(addresses, d.Node.Announce()...)
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": d.Node.Name, "code": code, "expires": exp,
			"port": d.Node.DevicePort, "fingerprint": d.CA.Fingerprint(), "addresses": addresses})
	})
	mux.HandleFunc("POST "+prefix+"/machines/join", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST "+prefix+"/machines/remove", func(w http.ResponseWriter, r *http.Request) {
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
		// held: the machines it introduced here, cut off now until an
		// admin here confirms them (node/held.go).
		held := []string{}
		for name, h := range d.Node.HeldMachines() {
			if h.Because == b.Name {
				held = append(held, name)
			}
		}
		sort.Strings(held)
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": b.Name, "told": told, "held": held})
	})
	mux.HandleFunc("POST "+prefix+"/machines/confirm", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		var b struct{ Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Name == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"name": "…"}`)
			return
		}
		// revoked: it was revoked here by hand before it was held, and
		// the confirm leaves that as it is.
		revoked, err := d.Node.Confirm(b.Name)
		if err != nil {
			httpapi.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": b.Name, "revoked": revoked})
	})
	mux.HandleFunc("POST "+prefix+"/machines/resolve", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("GET "+prefix+"/outbox", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST "+prefix+"/outbox/cancel", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST "+prefix+"/machines/leave", func(w http.ResponseWriter, r *http.Request) {
		d, ok := need(w)
		if !ok {
			return
		}
		// On its own (linked with no machine), leaving only cancels the
		// introductions under way; nothing shared is emptied. Say which.
		var cancelled []string
		if len(d.Node.List()) == 0 {
			cancelled = underWay(d.Node)
		}
		names, err := d.Node.Leave(r.Context())
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := map[string]any{"left": names}
		if len(cancelled) > 0 {
			out["cancelled"] = cancelled
		}
		httpapi.WriteJSON(w, http.StatusOK, out)
	})
}

// underWay is the machines an introduction is under way with: the ones
// this machine is joining and the ones introduced to it, sorted.
func underWay(n *node.Manager) []string {
	joining, expecting := n.Introductions()
	var out []string
	for _, j := range joining {
		out = append(out, j.Name)
	}
	for _, e := range expecting {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// memberRows is every member this machine isn't linked with yet, by name.
func memberRows(n *node.Manager) []MemberRow {
	linked := map[string]bool{n.Name: true}
	for _, x := range n.List() {
		linked[x.Name] = true
	}
	rows := map[string]MemberRow{}
	held := map[string]string{}
	for _, r := range n.Members() {
		held[r.Name] = r.CAFingerprint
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
		r.CAFingerprint = held[r.Name]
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
