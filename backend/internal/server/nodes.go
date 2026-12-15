package server

// Multi-node (internal/node): the routes other machines of the workspace
// call, on the device listener only (never on 127.0.0.1:7340 or the unix
// socket), and the local ones `agentctl machines` calls on the unix socket.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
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
		if paired {
			// A paired board or phone probing the machines' routes leaves a
			// trace, like any other refusal (auditRefused).
			s.Audit.Log(devices.AuditEntry{Device: deviceCaller(d).String(), Action: r.Method + " " + r.URL.Path,
				Status: http.StatusForbidden, Detail: "refused: only machines may call /node/v1"})
		}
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

// localMachines adds the unix-socket routes behind `agentctl machines`.
func (s *Server) localMachines(mux *http.ServeMux) {
	need := func(w http.ResponseWriter) bool {
		if s.Node == nil {
			writeErr(w, http.StatusNotImplemented, "this machine isn't set up for a workspace (no network listener: deviceAddr is empty)")
			return false
		}
		return true
	}
	mux.HandleFunc("GET /local/machines", func(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, http.StatusOK, map[string]any{"name": s.Node.Name, "machines": rows})
	})
	mux.HandleFunc("POST /local/machines/invite", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		code, exp, err := s.Node.Invite()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": s.Node.Name, "code": code, "expires": exp,
			"port": s.Node.DevicePort, "fingerprint": s.CA.Fingerprint()})
	})
	mux.HandleFunc("POST /local/machines/join", func(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, http.StatusOK, map[string]any{"name": x.Name, "address": x.Address, "scope": devices.NodeJoinScope})
	})
	mux.HandleFunc("POST /local/machines/remove", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("GET /local/outbox", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		rows := []OutboxRow{}
		for _, x := range s.Node.List() {
			rows = append(rows, OutboxRow{Machine: x.Name, Waiting: s.Node.Waiting(x.Name), Answers: s.Node.Answers(x.Name)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"outbox": rows})
	})
	mux.HandleFunc("POST /local/outbox/cancel", func(w http.ResponseWriter, r *http.Request) {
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
	mux.HandleFunc("POST /local/machines/leave", func(w http.ResponseWriter, r *http.Request) {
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

// RunNode wires the workspace to this machine's agents and keeps the links
// up until ctx ends: this machine's own agents go out to the others
// (re-indexed on every change), theirs come into the snapshot every screen
// reads, and a machine's state changing redraws the screens. It wires
// first, unless WireNode already did.
func (s *Server) RunNode(ctx context.Context) {
	if !s.nodeWired {
		s.WireNode()
	}
	n := s.Node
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

// tellMachines has the node publish its events on the deck's notifier (the
// machines topic, which /v1/events reads). Setting it again changes nothing.
func (s *Server) tellMachines() {
	events := s.Store.Notifier()
	s.Node.OnEvent(func(e node.Event) {
		notifier.Publish(events, notifier.Machines, notifier.Machine{Kind: e.Kind, Machine: e.Machine, Since: e.Since})
	})
}

// WireNode sets what the workspace and the store take from this server.
// serve calls it before any goroutine starts, so none reads a field while
// it is set.
func (s *Server) WireNode() {
	n := s.Node
	d := s.DeckModel()
	n.LocalAgents = func() []model.Agent { return d.LocalSnapshot().Agents }
	n.Changed = s.Store.Touch
	s.tellMachines()
	if n.Exec == nil {
		// A call from another machine runs as its /v1 API would for that
		// machine's device: the same scope check and audit, plus who asked.
		n.Exec = func(from devices.Device, c node.Call) (int, []byte) {
			s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: c.Method + " " + c.Path, Detail: "from " + from.Name + ", asked by " + c.By + ", key " + c.Key})
			return s.Dispatch(from, c.Method, c.Path, c.Body)
		}
	}
	d.Machine = readdeck.MachineFunc(func() string {
		if len(n.List()) == 0 {
			return ""
		}
		return n.Name
	})
	d.Remote = n
	s.nodeWired = true
}

// forward sends a call for another machine's agent (<id>@<tag>) to that
// machine as the same call on its own id: now when it can be reached (the
// answer comes back as if the agent were here), else into its outbox: 202
// {"waiting": machine, "position": n, "key"}. Both machines' audit logs say
// who asked.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, id string) {
	code, out := s.forwardCall(r.Context(), callerOf(r), r.Method, r.URL.Path, r.URL.RawQuery, id, func() ([]byte, error) {
		return io.ReadAll(io.LimitReader(r.Body, 1<<20))
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if len(out) > 0 {
		_, _ = w.Write(out)
	}
}

// forwardCall is forward for who, whatever sent the call (the API, MCP):
// the status and body it answers with. body reads the call's body.
//
// The other machine runs the call as this machine, whose scope is admin, so
// it must get the very call checked here: only an agent id the deck makes
// and one of the API's calls for an agent (agentCall) go; a path with a
// "?", "#", "%", "..", an empty part or another route is refused, with a
// forward line.
func (s *Server) forwardCall(ctx context.Context, who, method, urlPath, query, id string, body func() ([]byte, error)) (int, []byte) {
	rest, cut := strings.CutPrefix(urlPath, "/v1/agents/"+id+"/")
	if !cut || !model.ValidID(id) || !agentCall(rest) {
		s.Audit.Log(devices.AuditEntry{Device: who, Action: "forward " + method + " " + urlPath,
			Status: http.StatusBadRequest, Detail: "not sent: not a call for an agent"})
		return errBody(http.StatusBadRequest, "bad path")
	}
	machine, localID, ok := s.Node.RemoteOwner(id)
	if !ok {
		return errBody(http.StatusNotFound, "no machine of this workspace has the tag in "+id)
	}
	raw, err := body()
	if err != nil {
		return errBody(http.StatusBadRequest, err.Error())
	}
	path := "/v1/agents/" + localID + "/" + rest
	if query != "" {
		path += "?" + query
	}
	by := who + "@" + s.Node.Name // as written, never read back first
	a, queued, pos, err := s.Node.Forward(ctx, machine, by, method, path, raw)
	entry := devices.AuditEntry{Device: who, Action: "forward " + method + " " + urlPath}
	switch {
	case err != nil:
		entry.Status, entry.Detail = http.StatusServiceUnavailable, "to "+machine+": "+err.Error()
		s.Audit.Log(entry)
		return errBody(http.StatusServiceUnavailable, err.Error())
	case queued != nil:
		entry.Status, entry.Detail = http.StatusAccepted, "waits for "+machine+", key "+queued.Key
		s.Audit.Log(entry)
		return jsonBody(http.StatusAccepted, map[string]any{"waiting": machine, "position": pos, "key": queued.Key})
	}
	entry.Status, entry.Detail = a.Code, "ran on "+machine
	s.Audit.Log(entry)
	if len(a.Body) > 0 && a.Code != http.StatusNoContent {
		return a.Code, a.Body
	}
	return a.Code, nil
}

// remoteAgent is the agent a call is for when it is another machine's
// (<id>@<tag>, multi-node), and what the call does to it: the API sends
// such a call to that machine (forward).
func (s *Server) remoteAgent(path string) (id, rest string, ok bool) {
	if !strings.HasPrefix(path, "/v1/agents/") {
		return "", "", false
	}
	id, rest, _ = strings.Cut(strings.TrimPrefix(path, "/v1/agents/"), "/")
	return id, rest, s.Node != nil && strings.Contains(id, "@")
}

// agentCalls are the API's calls for an agent, /v1/agents/{id}/<call>
// (and queue/{qid}/cancel): the only calls that go to another machine.
// TestAgentCallsAreTheRoutes keeps it in step with the bus's routes.
var agentCalls = map[string]bool{
	"answer": true, "prompt": true, "queue": true, "focus": true, "interrupt": true, "dismiss": true,
	"move": true, "attention": true, "hat": true, "resume": true, "pet/hatch": true, "handoff": true,
	"rank": true, "project": true,
}

// agentCall: rest is one of the API's calls for an agent.
func agentCall(rest string) bool {
	if agentCalls[rest] {
		return true
	}
	q, ok := strings.CutPrefix(rest, "queue/")
	qid, cancel := strings.CutSuffix(q, "/cancel")
	return ok && cancel && validPart(qid)
}

// partRe is a queue or session id as the deck makes them, one part of a
// path: letters, digits, "-", "_" and ".", never first, so never "." or "..".
var partRe = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}$`)

func validPart(s string) bool { return partRe.MatchString(s) }

// OutboxRow is one machine's part of GET /local/outbox: its waiting calls,
// oldest first, and its recent answers, newest first.
type OutboxRow struct {
	Machine string        `json:"machine"`
	Waiting []node.Call   `json:"waiting"`
	Answers []node.Answer `json:"answers"`
}
