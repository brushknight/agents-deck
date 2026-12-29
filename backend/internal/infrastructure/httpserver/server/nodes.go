package server

// Multi-node (internal/infrastructure/httpserver/node): the routes other machines of the workspace
// call, on the device listener only (never on 127.0.0.1:7340 or the unix
// socket), and the local ones `agentctl machines` calls on the unix socket.

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	machinesvc "github.com/brushknight/agents-deck/backend/internal/application/services/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// ServeNode answers /node/v1/ on the device listener. Only the CA, the
// join itself (like POST /v1/pair, the code is the key) and a removed
// machine's question whether it was removed (signed by its CA) are served
// without a certificate; the rest is for machines that joined: kind node only,
// every other device gets 403.
func (s *Server) ServeNode(w http.ResponseWriter, r *http.Request, d devices.Device, paired bool) {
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
	case "POST /removed":
		s.Node.ServeRemoved(w, r)
		return
	}
	if !paired || d.Kind != devices.Node {
		if paired {
			// A paired board or phone probing the machines' routes leaves a
			// trace, like any other refusal (AuditRefused).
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
	case "POST /members":
		s.Node.ServeMembers(w, r, d)
	case "POST /feed":
		s.Node.ServeFeed(w, r, d)
	case "POST /act":
		s.Node.ServeAct(w, r, d)
	case "POST /attach":
		s.Node.ServeAttach(w, r, d)
	case "POST /results":
		s.Node.ServeResults(w, r, d)
	case "POST /view/start":
		s.Node.ServeViewStart(w, r, d)
	case "POST /view/open":
		s.Node.ServeViewOpen(w, r, d)
	case "POST /view/close":
		s.Node.ServeViewClose(w, r, d)
	case "POST /view/read":
		s.Node.ServeViewRead(w, r, d)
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

// RunNode wires the workspace to this machine's agents and keeps the links
// up until ctx ends: this machine's own agents go out to the others
// (re-indexed on every change), theirs come into the snapshot every screen
// reads, and a machine's state changing redraws the screens. Both come from
// the deck's notifier. It wires first, unless WireNode already did.
// The channel closes once both loops have ended.
func (s *Server) RunNode(ctx context.Context) <-chan struct{} {
	if !s.nodeWired {
		s.WireNode()
	}
	n := s.Node
	events := s.Notifier()
	changes, stop := notifier.Subscribe(events, notifier.Deck)
	machines, unsub := notifier.Subscribe(events, notifier.Machines)
	var loops sync.WaitGroup
	loops.Add(2)
	go func() {
		defer loops.Done()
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
	go func() { defer loops.Done(); n.Run(ctx) }()
	done := make(chan struct{})
	go func() { loops.Wait(); close(done) }()
	return done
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
	if n.ReadResults == nil {
		n.ReadResults = s.readForMachine
	}
	s.wireViews()
	d.Machine = readdeck.MachineFunc(func() string {
		if len(n.List()) == 0 {
			return ""
		}
		return n.Name
	})
	d.Color = readdeck.MachineColorFunc(n.Color)
	d.Remote = n
	s.nodeWired = true
}

// machineService is the workspace's service, over this server's node.
func (s *Server) machineService() *machinesvc.Service {
	return machinesvc.NewService(func() machinesvc.Parts {
		p := machinesvc.Parts{Commands: func() []bus.Message { return s.Commands().Messages() }, Now: time.Now, Zone: time.Local}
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
func (s *Server) runFromMachine(from devices.Device, c machines.Call) (int, []byte) {
	action := c.Method + " " + c.Path
	asked := devices.AuditEntry{Device: from.Name, Action: action, Detail: "from " + from.Name + ", asked by " + c.By + ", key " + c.Key}
	// A part of a handover's archive, or an ask whether it is packed yet,
	// writes no lines when it runs as asked: the export's end writes one.
	// Whether it is one is said by the command decoded (Answer.Quiet), so
	// the line saying who asked waits for the answer, with its own time;
	// a refusal or a failure writes both lines.
	wait := mayBeQuiet(c.Path)
	if wait {
		asked.Time = time.Now().UTC()
	} else {
		s.Audit.Log(asked)
	}
	a, err := s.machineService().Admit(from, c)
	if err != nil {
		if wait {
			s.Audit.Log(asked)
		}
		detail := "not run: not a call for an agent"
		var refused *bus.RefusedError
		switch {
		case errors.As(err, &refused) && refused.LocalOnly:
			detail = "refused: on this computer only"
		case errors.As(err, &refused):
			detail = "refused: " + string(refused.By.Scope) + ", needs " + string(refused.Need)
		case errors.Is(err, machinesvc.ErrBadScope):
			detail = "not run: no such scope"
		case errors.Is(err, machinesvc.ErrGoesOn):
			detail = "refused: never goes on to a third machine"
		}
		s.Audit.Log(devices.AuditEntry{Device: from.Name, Action: action, Status: httpapi.StatusOf(err), Detail: detail})
		return httpapi.ErrorBody(httpapi.StatusOf(err), err.Error())
	}
	defer s.Devices.Seen(a.From.Name)
	by := deviceCaller(a.From)
	by.FromMachine = true // the services keep it here (never sent on)
	// The call has no client to end it, so a command waits for a held agent
	// no longer than dispatchWait.
	ctx := bus.WithLockWait(context.Background(), dispatchWait)
	logged := s.LogsCall(c.Method)
	if logged {
		ctx = bus.WithAudited(ctx) // the line is written here, as audited writes it
	}
	// Every command Admit can name has its handler (TestEveryAgentCallHasItsHandler).
	ans := httpapi.Answer{Code: http.StatusNotFound, Body: map[string]string{"error": "not found"}}
	if call, ok := s.AgentCalls[a.Route]; ok {
		ans = call(ctx, s.Commands(), by, a.AgentID, a.QueueID, bytes.NewReader(a.Body))
	} else if call, ok := nodeCall(a.Route); ok {
		ans = call(ctx, s.Commands(), by, a.AgentID, a.QueueID, bytes.NewReader(a.Body))
	}
	quiet := wait && ans.Quiet && ans.Code < 300
	if wait && !quiet {
		s.Audit.Log(asked)
	}
	switch {
	case logged && quiet:
		s.trafficAfter(by.String(), c.Method, c.Path, ans.Code) // counted, with no line
	case logged:
		s.LogCall(by.String(), c.Method, c.Path, ans.Code, ans.Note)
	}
	if ans.Body == nil {
		return ans.Code, nil
	}
	return httpapi.JSONBody(ans.Code, ans.Body)
}

// ForwardCall sends a call for another machine's agent (<id>@<tag>) to
// that machine as the same call on its own id: now when it can be reached
// (the answer comes back as if the agent were here), else into its
// outbox: 202 {"waiting": machine, "position": n, "key"}. Both machines'
// audit logs say who asked. The API (httpserver.Forwarding) and MCP send
// through it.
//
// It gives the status and body to answer with, for by, whatever sent the
// call; body reads the call's body.
//
// The machine service sends only what the forward rule takes (an agent id
// the deck makes and one of the API's calls for an agent; no "?", "#",
// "%", "..", empty part, other route or query); anything else is refused
// here with a forward line. The other machine reads the call with the same
// rule and runs it with by's scope.
func (s *Server) ForwardCall(ctx context.Context, by access.Caller, method, urlPath, id string, body func() ([]byte, error)) (int, []byte) {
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

// auditForward is the forward line of a call for a whole machine sent to
// machine (a start, a restore): who asked, and what came of it there.
func auditForward(by access.Caller, method, path, machine string, code int, err error) devices.AuditEntry {
	entry := devices.AuditEntry{Device: by.String(), Action: "forward " + method + " " + path + " to " + machine}
	if err != nil {
		entry.Status, entry.Detail = httpapi.StatusOf(err), "not run: "+err.Error()
		return entry
	}
	entry.Status, entry.Detail = code, "ran on "+machine
	return entry
}

// RemoteAgent is the agent a call is for when it is another machine's
// (<id>@<tag>, multi-node), and what the call does to it: the API sends
// such a call to that machine (ForwardCall).
func (s *Server) RemoteAgent(path string) (id, rest string, ok bool) {
	if !strings.HasPrefix(path, "/v1/agents/") {
		return "", "", false
	}
	id, rest, _ = strings.Cut(strings.TrimPrefix(path, "/v1/agents/"), "/")
	if resultRoutes[rest] {
		return id, rest, false // the results service reads it over its own route (results.go)
	}
	return id, rest, s.Node != nil && strings.Contains(id, "@")
}

// resultRoutes are the calls for an agent the results service answers,
// for this machine's agents and others' alike: not forwarded as calls.
var resultRoutes = map[string]bool{"result": true, "result/diff": true, "result/file": true}

// agentCall: rest is one of the API's calls for an agent (the forward rule,
// domain/machine).
func agentCall(rest string) bool { return machinerule.AgentCall(rest) }

// validPart: s is a queue or session id as the deck makes them.
func validPart(s string) bool { return machinerule.ValidPart(s) }

// RemoteCall sends a call for another machine's agent (id) there, as the
// API sends a request (httpserver.Forwarding): the edit rule for a rank or
// project first, then the call with the body it was sent. A change also
// gets the API's own line for it, beside the forward line. MCP's tools and
// Deck Link's commands call it for who, the token or board that called; it
// answers with that machine's status and body.
func (s *Server) RemoteCall(who devices.Device, method, path, id, rest string, raw []byte) (int, []byte) {
	by := deviceCaller(who)
	code, err := s.RemoteEdit(by, method, id, rest, func() []byte { return raw })
	var out []byte
	if err != nil {
		code, out = httpapi.ErrorBody(code, err.Error())
	} else {
		code, out = s.ForwardCall(context.Background(), by, method, path, id, func() ([]byte, error) { return raw, nil })
	}
	if method != http.MethodGet {
		s.LogCall(by.String(), method, path, code, "")
	}
	return code, out
}
