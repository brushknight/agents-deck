// Package machine is the workspace's service (multi-node): the list of the
// other machines, a call for another machine's agent sent there, and a call
// from another machine run here.
//
// A call goes between machines as the API call it is (method, path, body),
// with who asked and the scope they hold where they asked. The sending
// machine checks the caller and the edit rule, then sends only a call the
// forward rule (domain/machine) takes. The receiving machine reads it with
// the same rule, finds the command it stands for, and runs it with the
// caller's scope, never with the machine's own (admin): a caller who may
// only act there may only act here.
package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/machinelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Parts is what the service works on.
type Parts struct {
	Machines machines.Machines // nil: this machine is in no workspace
	// Commands are the commands a received call may stand for: the bus's,
	// each named by its route.
	Commands func() []bus.Message
	// Now is the clock, and Zone the time zone, the away words are written
	// in ("out of reach since 14:02"). nil Zone: UTC.
	Now  func() time.Time
	Zone *time.Location
}

// Service lists the machines and moves calls between them.
type Service struct{ parts func() Parts }

// NewService is the service over the parts parts gives, asked for on every
// call, so a part wired later counts.
func NewService(parts func() Parts) *Service { return &Service{parts: parts} }

// Register puts the machine queries on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.List)
}

// List is every other machine of the workspace and how it is now, by name;
// none when this machine is in no workspace.
func (s *Service) List(_ context.Context, _ machinelist.MachineListQuery) ([]machines.State, error) {
	p := s.parts()
	if p.Machines == nil {
		return []machines.State{}, nil
	}
	return p.Machines.States(), nil
}

// Sent is a call for another machine's agent once it went: the machine's
// answer when it ran now, or the call waiting in the outbox and its place.
type Sent struct {
	Machine  string
	Answer   machines.Answer
	Waiting  *machines.Call
	Position int
}

// AwayError: the call could not go to Machine now, and does not wait for it:
// a read, a call the away rule refuses (its words say since when), or the
// outbox failed. The API answers 503 with Err's words.
type AwayError struct {
	Machine string
	Err     error
}

func (e *AwayError) Error() string { return e.Err.Error() }
func (e *AwayError) Unwrap() error { return e.Err }

// ErrBadPath is a call between machines the forward rule refuses: nothing
// is sent, nothing runs.
var ErrBadPath = apperrors.With(apperrors.ErrInvalid, "bad path")

// ErrBadScope is a received call that names a scope that isn't one.
var ErrBadScope = apperrors.With(apperrors.ErrInvalid, "bad scope")

// Forward sends a call for another machine's agent (id, <local id>@<tag>)
// to that machine as the same call on its own id, for by, whose scope and
// edit rule were checked here. Only a call the forward rule takes goes: an
// agent id the deck makes and one of the API's calls for an agent, and no
// query (no call for an agent reads one); anything else is ErrBadPath and
// nothing is sent. body reads the call's body.
func (s *Service) Forward(ctx context.Context, by access.Caller, method, urlPath, id string, body func() ([]byte, error)) (Sent, error) {
	p := s.parts()
	rest, cut := strings.CutPrefix(urlPath, "/v1/agents/"+id+"/")
	if !cut || !model.ValidID(id) || !machine.AgentCall(rest) {
		return Sent{}, ErrBadPath
	}
	name, localID, ok := "", "", false
	if p.Machines != nil {
		name, localID, ok = p.Machines.RemoteOwner(id)
	}
	if !ok {
		return Sent{}, apperrors.With(apperrors.ErrMissing, "no machine of this workspace has the tag in "+id)
	}
	raw, err := body()
	if err != nil {
		return Sent{}, apperrors.With(apperrors.ErrInvalid, err.Error())
	}
	if len(raw) > 0 && !json.Valid(raw) {
		// It could never go (a call carries its body as JSON), and the away
		// rule can't read its mode: say so, not that the machine is away.
		return Sent{}, apperrors.With(apperrors.ErrInvalid, "bad json")
	}
	c := machines.Call{
		By:     by.String() + "@" + p.Machines.Self(), // as written, never read back first
		Scope:  string(by.Scope),
		Method: method,
		Path:   "/v1/agents/" + localID + "/" + rest,
		Body:   raw,
	}
	// The away rule decides here, before anything is sent, so every way in
	// (the API, the CLI, MCP, Deck Link) refuses the same calls with the
	// same words.
	wait := machine.MayWait(method, rest, raw)
	a, waiting, pos, err := p.Machines.Forward(ctx, name, c, wait)
	var away *machines.OutOfReach
	switch {
	case errors.As(err, &away) && method != "GET":
		// Reads keep their short "<machine> is out of reach".
		words := machine.Refusal(name, rest, away.Since.In(p.zone()), p.now(), away.NoAnswer)
		return Sent{Machine: name}, &AwayError{Machine: name, Err: errors.New(words)}
	case err != nil:
		return Sent{Machine: name}, &AwayError{Machine: name, Err: err}
	case waiting != nil:
		return Sent{Machine: name, Waiting: waiting, Position: pos}, nil
	}
	return Sent{Machine: name, Answer: a}, nil
}

func (p Parts) now() time.Time {
	if p.Now == nil {
		return time.Time{}
	}
	return p.Now().In(p.zone())
}

func (p Parts) zone() *time.Location {
	if p.Zone == nil {
		return time.UTC
	}
	return p.Zone
}

// Admitted is a call another machine sent, once Admit let it run here:
// who it runs as, the command or query it stands for (named by its route,
// as the bus names it), and the agent and queued prompt it names.
type Admitted struct {
	From    devices.Device // the machine, holding the scope of who asked there
	Route   string         // the command's name: "POST /v1/agents/{id}/prompt"
	AgentID string
	QueueID string // a queue cancel's {qid}; "" for every other call
}

// Admit checks a call another machine (from) sent before it runs here. It
// must be one of the API's calls for one of this machine's own agents, read
// with the forward rule, and the scope of the caller who asked there (at
// most from's own) must cover the command it stands for. It gives the call
// as the command to send, with from holding that scope as its caller; or
// ErrBadPath, ErrBadScope or a *bus.RefusedError naming who asked.
func (s *Service) Admit(from devices.Device, c machines.Call) (Admitted, error) {
	p := s.parts()
	id, rest, ok := machine.Received(c.Path)
	var cmd bus.Message
	if ok {
		cmd = command(p, c.Method, machine.Pattern(rest))
	}
	if cmd == nil {
		return Admitted{From: from}, ErrBadPath
	}
	scope, ok := machine.Scope(c.Scope, from.Scope)
	if !ok {
		return Admitted{From: from}, ErrBadScope
	}
	asker := access.ParseCaller(c.By).Holding(scope, access.Network)
	if cmd.Surface() == access.Local {
		return Admitted{From: from}, &bus.RefusedError{By: asker, Need: cmd.Need(), LocalOnly: true}
	}
	if !scope.Allows(cmd.Need()) {
		return Admitted{From: from}, &bus.RefusedError{By: asker, Need: cmd.Need(), Why: whyRefused(from, c.Scope, cmd.Need())}
	}
	from.Scope = scope
	return Admitted{From: from, Route: cmd.Name(), AgentID: id, QueueID: machine.QueueID(rest)}, nil
}

// whyRefused says why a call from machine from holds too little here, when
// it isn't only who asked there: a machine older than 0.8.0 names no scope,
// so its calls hold act and nothing more; and a caller's scope is cut to
// the machine's own.
func whyRefused(from devices.Device, asked string, need access.Scope) string {
	if asked == "" {
		return fmt.Sprintf("%s runs agents deck older than 0.8.0, which doesn't say who asked there, so its calls may only act here. "+
			"Update agents deck on %s to make this change from there, or make it on the machine the agent runs on", from.Name, from.Name)
	}
	if s, err := access.ParseScope(asked); err == nil && s.Allows(need) && !from.Scope.Allows(need) {
		return fmt.Sprintf("%s itself may only %s here: agentctl devices scope %s %s", from.Name, scopeWord(from.Scope), from.Name, need)
	}
	return ""
}

func scopeWord(s access.Scope) string {
	if s == "" {
		return "do nothing"
	}
	return string(s)
}

// command is the bus's command named method /v1/agents/{id}/<pattern>, or
// nil.
func command(p Parts, method, pattern string) bus.Message {
	if p.Commands == nil {
		return nil
	}
	// The prefix and the pattern stay two strings: the golden route scan
	// takes a whole "/v1/..." string for a route of its own.
	name := method + " " + "/v1/agents/" + "{id}/" + pattern
	for _, m := range p.Commands() {
		if m.Name() == name {
			return m
		}
	}
	return nil
}
