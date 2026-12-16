package server

// Multi-node (internal/node): the routes other machines of the workspace
// call, on the device listener only (never on 127.0.0.1:7340 or the unix
// socket), and the local ones `agentctl machines` calls on the unix socket.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	machinesvc "github.com/brushknight/agents-deck/backend/internal/application/services/machine"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/node"
)

// serveNode answers /node/v1/ on the device listener. Only the CA and the
// join itself are served without a certificate (like POST /v1/pair, the
// code is the key); the rest is for machines that joined: kind node only,
// every other device gets 403.
func (s *Server) serveNode(w http.ResponseWriter, r *http.Request, d devices.Device, paired bool) {
	if s.Node == nil {
		httpapi.WriteError(w, http.StatusNotFound, "this machine isn't set up for a workspace")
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
		httpapi.WriteError(w, http.StatusForbidden, "only machines of this workspace may call /node/v1")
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
		httpapi.WriteError(w, http.StatusNotFound, "not found")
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
			httpapi.WriteError(w, http.StatusNotImplemented, "this machine isn't set up for a workspace (no network listener: deviceAddr is empty)")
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
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": s.Node.Name, "machines": rows})
	})
	mux.HandleFunc("POST /local/machines/invite", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		code, exp, err := s.Node.Invite()
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": s.Node.Name, "code": code, "expires": exp,
			"port": s.Node.DevicePort, "fingerprint": s.CA.Fingerprint()})
	})
	mux.HandleFunc("POST /local/machines/join", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Address, Code string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Address == "" || b.Code == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"address": "host[:port]", "code": "…"}`)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		x, err := s.Node.Join(ctx, b.Address, b.Code)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": x.Name, "address": x.Address, "scope": devices.NodeJoinScope})
	})
	mux.HandleFunc("POST /local/machines/remove", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Name == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"name": "…"}`)
			return
		}
		told, err := s.Node.Remove(r.Context(), b.Name)
		if err != nil {
			httpapi.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"name": b.Name, "told": told})
	})
	mux.HandleFunc("GET /local/outbox", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		rows := []OutboxRow{}
		for _, x := range s.Node.List() {
			rows = append(rows, OutboxRow{Machine: x.Name, Waiting: s.Node.Waiting(x.Name), Answers: s.Node.Answers(x.Name)})
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"outbox": rows})
	})
	mux.HandleFunc("POST /local/outbox/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		var b struct{ Key string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.Key == "" {
			httpapi.WriteError(w, http.StatusBadRequest, `body must be {"key": "…"}`)
			return
		}
		for _, x := range s.Node.List() {
			if s.Node.Cancel(x.Name, b.Key) {
				s.Audit.Log(devices.AuditEntry{Device: "local", Action: "cancel waiting call", Status: http.StatusNoContent, Detail: "for " + x.Name + ", key " + b.Key})
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		httpapi.WriteError(w, http.StatusNotFound, "no waiting call with that key (it went already, or was cancelled)")
	})
	mux.HandleFunc("POST /local/machines/leave", func(w http.ResponseWriter, r *http.Request) {
		if !need(w) {
			return
		}
		names, err := s.Node.Leave(r.Context())
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]any{"left": names})
	})
}

// RunNode wires the workspace to this machine's agents and keeps the links
// up until ctx ends: this machine's own agents go out to the others
// (re-indexed on every change), theirs come into the snapshot every screen
// reads, and a machine's state changing redraws the screens. Both come from
// the deck's notifier. It wires first, unless WireNode already did.
func (s *Server) RunNode(ctx context.Context) {
	if !s.nodeWired {
		s.WireNode()
	}
	n := s.Node
	events := s.Notifier()
	changes, stop := notifier.Subscribe(events, notifier.Deck)
	machines, unsub := notifier.Subscribe(events, notifier.Machines)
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
			case e := <-machines:
				if e.Kind == "machines" {
					s.Store.Touch() // their agents' reachable changed
				}
			}
		}
	}()
	go n.Run(ctx)
}

// tellMachines has the node publish its events on the deck's notifier (the
// machines topic, which /v1/events and RunNode read). Setting it again
// changes nothing.
func (s *Server) tellMachines() {
	s.Node.SetNotifier(s.Store.Notifier())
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
		n.Exec = s.runFromMachine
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

// machineService is the workspace's service, over this server's node.
func (s *Server) machineService() *machinesvc.Service {
	return machinesvc.NewService(func() machinesvc.Parts {
		p := machinesvc.Parts{Commands: func() []bus.Message { return s.commands().Messages() }}
		if s.Node != nil {
			p.Machines = s.Node
		}
		return p
	})
}

// runFromMachine runs a call another machine (from) sent, on this machine:
// a line says who asked; the machine service checks the call with the
// scope of who asked there (never with the machine's own) and names the
// command it stands for; the API's call for an agent (agent_calls.go)
// reads the body and sends that command on the bus, with that scope, under
// the machine's name, and its route's audit line is written as the
// listeners write it. It never goes on to a third machine.
func (s *Server) runFromMachine(from devices.Device, c node.Call) (int, []byte) {
	action := c.Method + " " + c.Path
	s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: action, Detail: "from " + from.Name + ", asked by " + c.By + ", key " + c.Key})
	a, err := s.machineService().Admit(from, c)
	if err != nil {
		detail := "not run: not a call for an agent"
		var refused *bus.RefusedError
		switch {
		case errors.As(err, &refused) && refused.LocalOnly:
			detail = "refused: on this computer only"
		case errors.As(err, &refused):
			detail = "refused: " + string(refused.By.Scope) + ", needs " + string(refused.Need)
		case errors.Is(err, machinesvc.ErrBadScope):
			detail = "not run: no such scope"
		}
		s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: action, Status: httpapi.StatusOf(err), Detail: detail})
		return httpapi.ErrorBody(httpapi.StatusOf(err), err.Error())
	}
	defer s.Devices.Seen(a.From.Name)
	by := deviceCaller(a.From)
	// The call has no client to end it, so a command waits for a held agent
	// no longer than dispatchWait.
	ctx := bus.WithLockWait(context.Background(), dispatchWait)
	logged := s.logsCall(c.Method)
	if logged {
		ctx = context.WithValue(ctx, auditedKey{}, true) // the line is written here, as audited writes it
	}
	// Every command Admit can name has its handler (TestEveryAgentCallHasItsHandler).
	ans := httpapi.Answer{Code: http.StatusNotFound, Body: map[string]string{"error": "not found"}}
	if call, ok := httpserver.AgentCalls[a.Route]; ok {
		ans = call(ctx, s.commands(), by, a.AgentID, a.QueueID, bytes.NewReader(c.Body))
	}
	if logged {
		s.logCall(by.String(), c.Method, c.Path, ans.Code, ans.Note)
	}
	if ans.Body == nil {
		return ans.Code, nil
	}
	return httpapi.JSONBody(ans.Code, ans.Body)
}

// forward sends a call for another machine's agent (<id>@<tag>) to that
// machine as the same call on its own id: now when it can be reached (the
// answer comes back as if the agent were here), else into its outbox: 202
// {"waiting": machine, "position": n, "key"}. Both machines' audit logs say
// who asked.
func (s *Server) forward(w http.ResponseWriter, r *http.Request, id string) {
	code, out := s.forwardCall(r.Context(), checked(r), r.Method, r.URL.Path, id, func() ([]byte, error) {
		return io.ReadAll(io.LimitReader(r.Body, 1<<20))
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if len(out) > 0 {
		_, _ = w.Write(out)
	}
}

// forwardCall is forward for by, whatever sent the call (the API, MCP):
// the status and body it answers with. body reads the call's body.
//
// The machine service sends only what the forward rule takes (an agent id
// the deck makes and one of the API's calls for an agent; no "?", "#",
// "%", "..", empty part, other route or query); anything else is refused
// here with a forward line. The other machine reads the call with the same
// rule and runs it with by's scope.
func (s *Server) forwardCall(ctx context.Context, by access.Caller, method, urlPath, id string, body func() ([]byte, error)) (int, []byte) {
	sent, err := s.machineService().Forward(ctx, by, method, urlPath, id, body)
	entry := devices.AuditEntry{Device: by.String(), Action: "forward " + method + " " + urlPath}
	var away *machinesvc.AwayError
	switch {
	case errors.Is(err, machinesvc.ErrBadPath):
		entry.Status, entry.Detail = http.StatusBadRequest, "not sent: not a call for an agent"
		s.Audit.Log(entry)
		return httpapi.ErrorBody(http.StatusBadRequest, err.Error())
	case errors.As(err, &away):
		entry.Status, entry.Detail = http.StatusServiceUnavailable, "to "+away.Machine+": "+away.Err.Error()
		s.Audit.Log(entry)
		return httpapi.ErrorBody(http.StatusServiceUnavailable, away.Err.Error())
	case err != nil:
		return httpapi.ErrorBody(httpapi.StatusOf(err), err.Error())
	case sent.Waiting != nil:
		entry.Status, entry.Detail = http.StatusAccepted, "waits for "+sent.Machine+", key "+sent.Waiting.Key
		s.Audit.Log(entry)
		return httpapi.JSONBody(http.StatusAccepted, map[string]any{"waiting": sent.Machine, "position": sent.Position, "key": sent.Waiting.Key})
	}
	a := sent.Answer
	entry.Status, entry.Detail = a.Code, "ran on "+sent.Machine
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

// agentCall: rest is one of the API's calls for an agent (the forward rule,
// domain/machine).
func agentCall(rest string) bool { return machinerule.AgentCall(rest) }

// validPart: s is a queue or session id as the deck makes them.
func validPart(s string) bool { return machinerule.ValidPart(s) }

// OutboxRow is one machine's part of GET /local/outbox: its waiting calls,
// oldest first, and its recent answers, newest first.
type OutboxRow struct {
	Machine string        `json:"machine"`
	Waiting []node.Call   `json:"waiting"`
	Answers []node.Answer `json:"answers"`
}
