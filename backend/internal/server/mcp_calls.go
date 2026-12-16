package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// How an MCP tool reaches the deck: it builds the command or query and
// sends it on the bus, with the token's identity as the caller. Each tool
// answers, audits and records traffic as it did when it sent its calls
// through the web API: the API's audit line (its method and path, the
// HTTP status, the detail), the caller checked before anything it sent is
// read, and the same wait for an agent another action holds.

// mcpContext is the context of a tool's call: it has no client to end it,
// so a command waits for an agent another action holds no longer than
// dispatchWait, as a board's or a chat's does.
func mcpContext() context.Context {
	return bus.WithLockWait(context.Background(), dispatchWait)
}

// mcpAsk runs a tool's query. The bus checks the caller and audits a
// refusal; a query that goes through writes no line.
func mcpAsk[M bus.Message, R any](s *Server, who devices.Device, m M) (R, error) {
	r, err := bus.Ask[M, R](mcpContext(), s.Commands(), m)
	if !scopeRefused(err) {
		s.seen(who)
	}
	return r, mcpError(err)
}

// mcpRoute is the web API's route a tool's command stands for: the method
// and path its audit line names (the path as the log writes it, decoded),
// and the body the route was sent. The route read the body before the
// command ran: the most of it it read, and its answer to a body cut there.
type mcpRoute struct {
	method, path string
	body         any
	limit        int    // 0: the route reads no body
	tooLong      string // the route's answer to a body past limit
}

// mcpAnswer is another machine's answer to a call for one of its agents:
// its HTTP status and body, as that machine gave them.
type mcpAnswer struct {
	code int
	body []byte
}

// mcpDo sends a tool's command m as route, in the order the API took for
// it: the caller's scope (mcpCheck), another machine's
// agent (the call goes there: remoteCall), the body as the route read it,
// ready (what the route checks in it before it sends, a 400), then the
// command, under the route's one audit line. answer is the status and
// detail of a command that went through (nil: 204, none). remote is set,
// and r is empty, when another machine answered.
func mcpDo[M bus.Message, R any](s *Server, who devices.Device, route mcpRoute, m M,
	ready func(*M) error, answer func(R) (int, string)) (r R, remote *mcpAnswer, err error) {
	if err := s.mcpOddCheck(who, route); err != nil {
		return r, nil, err
	}
	if err := s.mcpCheck(who, route, m); err != nil {
		return r, nil, err
	}
	defer s.seen(who)
	raw, _ := json.Marshal(route.body)
	if route.body == nil {
		raw = nil
	}
	if id, rest, ok := s.RemoteAgent(route.path); ok && shapedPath(route.path) {
		a := s.remoteCall(who, route.method, route.path, id, rest, raw)
		if a.code >= 300 {
			return r, nil, answerError(a.code, a.body)
		}
		return r, &a, nil
	}
	if route.limit > 0 && len(raw) > route.limit {
		s.mcpLine(who, route, http.StatusBadRequest, "")
		return r, nil, errors.New(route.tooLong)
	}
	if ready != nil {
		if err := ready(&m); err != nil {
			s.mcpLine(who, route, http.StatusBadRequest, "")
			return r, nil, err
		}
	}
	// The line is the route's, written here; the bus leaves it to its
	// caller, as it does for the API's own requests.
	ctx := httpapi.WithAudited(mcpContext())
	r, err = bus.Send[M, R](ctx, s.Commands(), m)
	status, note := httpapi.StatusOf(err), ""
	if err == nil && answer != nil {
		status, note = answer(r)
	}
	s.mcpLine(who, route, status, note)
	return r, nil, mcpError(err)
}

// mcpRemoteAsk runs a tool's query for another machine's agent as the API
// ran it: the caller is checked here, then the call goes there.
func mcpRemoteAsk[M bus.Message](s *Server, who devices.Device, m M, path string) ([]byte, error) {
	if err := s.mcpOddCheck(who, mcpRoute{method: http.MethodGet, path: path}); err != nil {
		return nil, err
	}
	if err := s.mcpCheck(who, mcpRoute{method: http.MethodGet, path: path}, m); err != nil {
		return nil, err
	}
	defer s.seen(who)
	id, rest, _ := s.RemoteAgent(path)
	a := s.remoteCall(who, http.MethodGet, path, id, rest, nil)
	if a.code >= 300 {
		return nil, answerError(a.code, a.body)
	}
	return a.body, nil
}

// isRemote: path is a call for another machine's agent. A path with an
// id no deck makes never is: it stays here, where nothing has that id.
func (s *Server) isRemote(path string) bool {
	_, _, ok := s.RemoteAgent(path)
	return ok && shapedPath(path)
}

// shapedPath: every id in a tool's route path is one the deck makes (an
// agent id, with its machine's tag for another machine's agent; a queue or
// session id as one part), so the path reads as the route it stands for.
// An id a caller sent with a "/", "?", "#", "%" or ".." in it doesn't.
func shapedPath(path string) bool {
	if rest, ok := strings.CutPrefix(path, "/v1/agents/"); ok {
		id, call, _ := strings.Cut(rest, "/")
		return model.ValidID(id) && agentCall(call)
	}
	if rest, ok := strings.CutPrefix(path, "/v1/links/"); ok {
		a, b, _ := strings.Cut(rest, "/")
		return model.ValidID(a) && model.ValidID(b)
	}
	if rest, ok := strings.CutPrefix(path, "/v1/live/"); ok {
		sid, ok := strings.CutSuffix(rest, "/add")
		return ok && validPart(sid)
	}
	return true
}

// mcpOddCheck is the API's check of a tool's call whose path has an id no
// deck makes, as the API ran such a call before tools went on the bus: the
// tool escaped the id into the path, and the API read the path decoded,
// which is the path as the tool built it, "?", "#" and "%" in the id
// included. So the route it reads as decides the scope, refused with that
// route's line, before the caller's own check: a "/" in an id still asks
// for admin, and a "?" or a "%" in it changes nothing. A call that passes
// never goes to another machine (isRemote, mcpDo); here it finds no agent.
func (s *Server) mcpOddCheck(who devices.Device, route mcpRoute) error {
	if shapedPath(route.path) {
		return nil
	}
	if need := NeedScope(route.method, route.path); !who.Scope.Allows(need) {
		s.AuditRefused(who, route.method, route.path, need)
		return toolError(http.StatusForbidden, who.Name+" may "+string(who.Scope)+", this needs "+string(need))
	}
	return nil
}

// mcpCheck refuses a caller whose scope doesn't cover m before anything
// it sent is read, with the refusal's one audit line: the route, 403 and
// what the caller lacks, as the API refuses it (AuditRefused).
func (s *Server) mcpCheck(who devices.Device, route mcpRoute, m bus.Message) error {
	err := bus.Check(m)
	var refused *bus.RefusedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused) && !refused.LocalOnly:
		s.AuditRefused(who, route.method, route.path, refused.Need)
	default: // the API's route took it this far, and its line says so
		s.mcpLine(who, route, httpapi.StatusOf(err), "")
		s.seen(who)
	}
	return mcpError(err)
}

// mcpLine writes a tool's command's audit line as the API wrote it for
// route, and records its traffic once it went through.
func (s *Server) mcpLine(who devices.Device, route mcpRoute, status int, note string) {
	s.LogCall(deviceCaller(who).String(), route.method, route.path, status, note)
}

// remoteCall sends a call for another machine's agent (id) there, as the
// API sends a request (httpserver.Forwarding): the edit rule for a rank or project
// first, then the call with the body it was sent. A change also gets the
// API's own line for it, beside the forward line.
func (s *Server) remoteCall(who devices.Device, method, path, id, rest string, raw []byte) mcpAnswer {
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
	return mcpAnswer{code, out}
}

// mcpWaits is a tool's words for a call another machine's agent gets once
// that machine is back (forward's 202, {"waiting": "<machine>", ...}: the
// call waits in this machine's outbox), so the tool never says it was done;
// "" when the call ran there (a prompt that machine queued is its own 202,
// {"status": "queued"}, and is worded as queued).
func mcpWaits(id string, remote *mcpAnswer) string {
	if remote == nil || remote.code != http.StatusAccepted {
		return ""
	}
	var w struct {
		Waiting  string `json:"waiting"`
		Position int    `json:"position"`
		Key      string `json:"key"`
	}
	if json.Unmarshal(remote.body, &w) != nil || w.Waiting == "" {
		return ""
	}
	return fmt.Sprintf("waiting: %s is out of reach, so this call for %s waits in line (position %d) and goes when %s is back; "+
		"agentctl machines cancel %s takes it back before it goes", w.Waiting, id, w.Position, w.Waiting, w.Key)
}

// seen marks the device or token that called as active.
func (s *Server) seen(who devices.Device) {
	if s.Devices != nil {
		s.Devices.Seen(who.Name)
	}
}

// scopeRefused: the bus refused the caller's scope before the message ran.
func scopeRefused(err error) bool {
	var refused *bus.RefusedError
	return errors.As(err, &refused) && !refused.LocalOnly
}

// mcpError is a tool's error as MCP gives it: the API's words for it, and
// for a caller whose scope is too narrow, what to make instead.
func mcpError(err error) error {
	if err == nil {
		return nil
	}
	return wrapped{toolError(httpapi.StatusOf(err), err.Error()), err}
}

// wrapped is an error with MCP's words that is still the error it words.
type wrapped struct{ words, err error }

func (w wrapped) Error() string { return w.words.Error() }
func (w wrapped) Unwrap() error { return w.err }

// answerError is the error in another machine's answer.
func answerError(code int, body []byte) error { return toolError(code, errText(body)) }

func errText(body []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(body, &e) == nil {
		return e.Error
	}
	return ""
}

func toolError(code int, msg string) error {
	if msg == "" {
		msg = http.StatusText(code)
	}
	if code == http.StatusForbidden && strings.Contains(msg, ", this needs ") {
		msg += ": create a token with a wider scope in Settings, MCP"
	}
	return errors.New(msg)
}
