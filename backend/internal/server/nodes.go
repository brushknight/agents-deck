package server

// Multi-node (internal/node): the routes other machines of the workspace
// call, on the device listener only (never on 127.0.0.1:7340 or the unix
// socket), and the ones that run this machine's part: /local/machines for
// `agentctl machines` on the unix socket, and the same handlers as
// /admin/v1/machines for the dashboard (never on the network listener).

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/node"
)

// serveNode answers /node/v1/ on the device listener. Only the CA and the
// join itself are served without a certificate (like POST /v1/pair, the
// code is the key); the rest is for machines that joined: kind node only,
// every other device gets 403.
func (s *Server) serveNode(w http.ResponseWriter, r *http.Request, d devices.Device, paired bool) {
	if s.Node == nil {
		writeErr(w, http.StatusNotFound, "this machine isn't set up for a workspace")
		return
	}
	route := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/node/v1")
	switch route {
	case "GET /ca":
		s.Node.ServeCA(w, r)
		return
	case "POST /join":
		s.Node.ServeJoin(w, r)
		return
	}
	if !paired || d.Kind != devices.Node {
		time.Sleep(300 * time.Millisecond)
		writeErr(w, http.StatusForbidden, "only machines of this workspace may call /node/v1")
		return
	}
	s.Devices.Seen(d.Name)
	s.Node.Heard(d.Name)
	switch route {
	case "POST /outbox":
		s.Node.ServeOutbox(w, r, d)
	case "POST /index":
		s.Node.ServeIndex(w, r, d)
	case "POST /act":
		s.Node.ServeAct(w, r, d)
	case "GET /hello":
		s.Node.ServeHello(w, r, d)
	case "POST /join/finish":
		s.Node.ServeJoinFinish(w, r, d)
	case "POST /leave":
		s.Node.ServeLeave(w, r, d)
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// MachineRow is one line of `agentctl machines` (GET /local/machines).
type MachineRow struct {
	node.State
	Address  string    `json:"address"`
	Joined   time.Time `json:"joined"`
	LastSeen time.Time `json:"lastSeen,omitzero"` // its last request here
	Scope    string    `json:"scope"`             // what it may do here
}

// noWorkspace says why this machine can't be in a workspace.
const noWorkspace = "this machine isn't set up for a workspace (no network listener: deviceAddr is empty)"

// machineRoutes adds the routes that run this machine's part of the
// workspace under prefix: "/local/" (unix socket, `agentctl machines`) or
// "/admin/v1/" (the dashboard and the unix socket). One implementation for
// both; under /admin/v1, GET machines without a network listener answers
// {"enabled": false, "why"} instead of 501, for the page to explain.
func (s *Server) machineRoutes(mux *http.ServeMux, prefix string) {
	need := func(w http.ResponseWriter) bool {
		if s.Node == nil {
			writeErr(w, http.StatusNotImplemented, noWorkspace)
			return false
		}
		return true
	}
	mux.HandleFunc("GET "+prefix+"machines", func(w http.ResponseWriter, r *http.Request) {
		if s.Node == nil && prefix != "/local/" {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "why": noWorkspace, "machines": []MachineRow{}, "words": machineWords()})
			return
		}
		if !need(w) {
			return
		}
		rows := []MachineRow{}
		states := map[string]node.State{}
		for _, st := range s.Node.States() {
			states[st.Name] = st
		}
		for _, x := range s.Node.List() {
			row := MachineRow{State: states[x.Name], Address: x.Address, Joined: x.Joined, LastSeen: s.Node.LastSeen(x.Name)}
			row.Name = x.Name
			if d, ok := s.Devices.Get(x.Name); ok {
				row.Scope = string(d.Scope)
			}
			rows = append(rows, row)
		}
		local := 0
		if s.Node.LocalAgents != nil {
			local = len(s.Node.LocalAgents())
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "name": s.Node.Name, "color": s.Node.Colors()[s.Node.Name], "version": s.Node.Version, "platform": node.Platform(),
			"agents": local, "machines": rows, "words": machineWords()})
	})
	mux.HandleFunc("POST "+prefix+"machines/invite", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		code, exp, err := s.Node.Invite()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		addrs := s.joinAddresses()
		cmd := "agentctl machines join <this machine's address>:" + s.Node.DevicePort + " " + code
		if len(addrs) > 0 {
			cmd = "agentctl machines join " + addrs[0] + " " + code
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": s.Node.Name, "code": code, "expires": exp,
			"port": s.Node.DevicePort, "fingerprint": s.CA.Fingerprint(), "command": cmd, "addresses": addrs})
	})
	// Check, before Join: is this the machine that made the code? The code
	// isn't used, so Join can follow.
	mux.HandleFunc("POST "+prefix+"machines/check", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Address, Code string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Address == "" || b.Code == "" {
			writeErr(w, http.StatusBadRequest, `body must be {"address": "host[:port]", "code": "…"}`)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		name, fp, err := s.Node.Check(ctx, b.Address, b.Code)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": name, "fingerprint": fp})
	})
	mux.HandleFunc("POST "+prefix+"machines/join", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Address, Code string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Address == "" || b.Code == "" {
			writeErr(w, http.StatusBadRequest, `body must be {"address": "host[:port]", "code": "…"}`)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		x, err := s.Node.Join(ctx, b.Address, b.Code)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": x.Name, "address": x.Address, "scope": devices.NodeJoinScope,
			"fingerprint": x.CAFingerprint})
	})
	mux.HandleFunc("POST "+prefix+"machines/remove", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Name == "" {
			writeErr(w, http.StatusBadRequest, `body must be {"name": "…"}`)
			return
		}
		told, err := s.Node.Remove(r.Context(), b.Name)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": b.Name, "told": told})
	})
	mux.HandleFunc("GET "+prefix+"outbox", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		rows := []OutboxRow{}
		for _, x := range s.Node.List() {
			rows = append(rows, OutboxRow{Machine: x.Name, Waiting: s.Node.Waiting(x.Name), Answers: s.Node.Answers(x.Name)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"outbox": rows})
	})
	mux.HandleFunc("POST "+prefix+"outbox/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Key string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Key == "" {
			writeErr(w, http.StatusBadRequest, `body must be {"key": "…"}`)
			return
		}
		for _, x := range s.Node.List() {
			if s.Node.Cancel(x.Name, b.Key) {
				s.Audit.Log(devices.AuditEntry{Device: "local", Action: "cancel waiting call", Status: http.StatusNoContent, Detail: "for " + x.Name + ", key " + b.Key})
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "no waiting call with that key (it went already, or was cancelled)")
	})
	mux.HandleFunc("POST "+prefix+"machines/leave", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		names, err := s.Node.Leave(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"left": names})
	})
}

// machineWords are what screens say about machines, from the service so no
// screen types them: the word for a machine that can't be reached, how long
// before "Ask me" asks, and what a machine that joins may do here.
func machineWords() map[string]any {
	return map[string]any{"away": node.AwayWord, "askAfterSeconds": int(node.AskAfter.Seconds()),
		"joinScope": string(devices.NodeJoinScope), "askOffersStartHere": node.AskOffersStartHere}
}

// joinAddresses are the host:port another machine can join this one at,
// best first: the addresses boards find the deck at (the .local name, then
// this computer's addresses), on the device port.
func (s *Server) joinAddresses() []string {
	out, seen := []string{}, map[string]bool{}
	for _, h := range s.DeviceHosts {
		if a := net.JoinHostPort(h, s.Node.DevicePort); h != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

// RunNode wires the workspace to this machine's agents and keeps the links
// up until ctx ends: this machine's own agents go out to the others
// (re-indexed on every change), theirs come into the snapshot every screen
// reads, and a machine's state changing redraws the screens.
func (s *Server) RunNode(ctx context.Context) {
	n := s.Node
	n.LocalAgents = func() []model.Agent { return s.Store.LocalSnapshot().Agents }
	n.Changed = s.Store.Touch
	if n.Exec == nil {
		// A call from another machine runs as its /v1 API would for that
		// machine's device: the same scope check and audit, plus who asked.
		n.Exec = func(from devices.Device, c node.Call) (int, []byte) {
			s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: c.Method + " " + c.Path, Detail: "from " + from.Name + ", asked by " + c.By + ", key " + c.Key})
			return s.Dispatch(from, c.Method, c.Path, c.Body)
		}
	}
	s.Store.Machine = func() (string, int) {
		if len(n.List()) == 0 {
			return "", 0
		}
		return n.Name, n.Colors()[n.Name]
	}
	s.Store.Remote = n.RemoteAgents
	changes, stop := s.Store.Subscribe()
	events, unsub := n.Subscribe()
	go func() {
		defer stop()
		defer unsub()
		n.ReindexLocal()
		for {
			select {
			case <-ctx.Done():
				return
			case <-changes:
				time.Sleep(100 * time.Millisecond) // coalesce bursts of hook events
				select {
				case <-changes:
				default:
				}
				n.ReindexLocal()
			case e := <-events:
				if e.Kind == "machines" {
					s.Store.Touch() // their agents' reachable changed
				}
			}
		}
	}()
	go n.Run(ctx)
}

// forward sends a call for another machine's agent (<id>@<tag>) to that
// machine as the same call on its own id: now when it can be reached (the
// answer comes back as if the agent were here), else into its outbox: 202
// {"waiting": machine, "position": n, "key"}. Both machines' audit logs say
// who asked.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, id string) {
	machine, localID, ok := s.Node.RemoteOwner(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "no machine of this workspace has the tag in "+id)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	path := "/v1/agents/" + localID + strings.TrimPrefix(r.URL.Path, "/v1/agents/"+id)
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	by := callerOf(r) + "@" + s.Node.Name
	a, queued, pos, err := s.Node.Forward(r.Context(), machine, by, r.Method, path, body)
	entry := devices.AuditEntry{Device: callerOf(r), Action: "forward " + r.Method + " " + r.URL.Path}
	switch {
	case err != nil:
		entry.Status, entry.Detail = http.StatusServiceUnavailable, "to "+machine+": "+err.Error()
		s.Audit.Log(entry)
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case queued != nil:
		entry.Status, entry.Detail = http.StatusAccepted, "waits for "+machine+", key "+queued.Key
		s.Audit.Log(entry)
		writeJSON(w, http.StatusAccepted, map[string]any{"waiting": machine, "position": pos, "key": queued.Key})
	default:
		entry.Status, entry.Detail = a.Code, "ran on "+machine
		s.Audit.Log(entry)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.Code)
		if len(a.Body) > 0 && a.Code != http.StatusNoContent {
			_, _ = w.Write(a.Body)
		}
	}
}

// OutboxRow is one machine's part of GET /local/outbox: its waiting calls,
// oldest first, and its recent answers, newest first.
type OutboxRow struct {
	Machine string        `json:"machine"`
	Waiting []node.Call   `json:"waiting"`
	Answers []node.Answer `json:"answers"`
}
