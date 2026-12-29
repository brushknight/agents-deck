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
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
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

// ErrGoesOn is a received call for a whole machine that names a third
// machine (a start there, a restore of its agents): a call runs only on the
// machine it reached, never goes on.
var ErrGoesOn = apperrors.With(apperrors.ErrInvalid, "a call from another machine runs only here: it never goes on to a third machine")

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
		words := machine.Refusal(name, rest, away.Why, away.Since.In(p.zone()), p.now())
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

// Target is another machine of the workspace a call for a whole machine
// can go to: its name, the tag its agents have here, and whether it can be
// reached now (since when not).
type Target struct {
	Name      string
	Tag       string
	Reachable bool
	AwaySince time.Time
}

// Lookup is the machine of the workspace that name names: its name, or the
// tag its agents have here, in any case. ok false for this machine itself,
// for a name no machine has, and when this machine is in no workspace.
func (s *Service) Lookup(name string) (Target, bool) {
	p := s.parts()
	if p.Machines == nil || name == "" {
		return Target{}, false
	}
	for _, st := range p.Machines.States() {
		tag := p.Machines.Tag(st.Name)
		if strings.EqualFold(st.Name, name) || (tag != "" && strings.EqualFold(tag, name)) {
			return Target{Name: st.Name, Tag: tag, Reachable: st.Reachable, AwaySince: st.AwaySince}, true
		}
	}
	return Target{}, false
}

// IsSelf says whether name is this machine's: its name or a tag the other
// machines give it, in any case.
func (s *Service) IsSelf(name string) bool {
	self := s.Self()
	if self == "" || name == "" {
		return false
	}
	if strings.EqualFold(name, self) {
		return true
	}
	for _, t := range s.parts().Machines.SelfTags() {
		if strings.EqualFold(name, t) {
			return true
		}
	}
	return false
}

// Self is this machine's name in the workspace; "" when it is in none.
func (s *Service) Self() string {
	p := s.parts()
	if p.Machines == nil || len(p.Machines.States()) == 0 {
		return ""
	}
	return p.Machines.Self()
}

// Send sends one of the API's calls for a whole machine (a start, a
// restore: the forward rule's DeckCall) to another machine of the
// workspace, for by, whose scope was checked here: now, never into the
// outbox, since starting or bringing back an agent a day later would
// surprise. The other machine runs it with by's scope. It gives that
// machine's answer; a machine that isn't one of the workspace is
// ErrMissing, one out of reach (or one that didn't answer) a 503 that
// says since when, and a call the forward rule refuses ErrBadPath.
func (s *Service) Send(ctx context.Context, by access.Caller, name, method, path string, body []byte) (machines.Answer, error) {
	p := s.parts()
	if !machine.DeckCall(method, path) {
		return machines.Answer{}, ErrBadPath
	}
	t, ok := s.Lookup(name)
	if !ok {
		return machines.Answer{}, NoMachine(name)
	}
	if !t.Reachable {
		return machines.Answer{}, apperrors.Refuse(503, OutOfReach(t, "it was not sent"))
	}
	c := machines.Call{
		By:     by.String() + "@" + p.Machines.Self(),
		Scope:  string(by.Scope),
		Method: method,
		Path:   path,
		Body:   body,
	}
	a, err := p.Machines.Act(ctx, t.Name, c)
	if err != nil {
		var away *machines.OutOfReach
		if errors.As(err, &away) && away.Why == machine.NotKept {
			return machines.Answer{}, apperrors.Refuse(503, t.Name+" can't keep which calls ran just now, so it did not run there. Try again in a moment")
		}
		if again, ok := s.Lookup(t.Name); ok && !again.Reachable {
			return machines.Answer{}, apperrors.Refuse(503, OutOfReach(again, "it was not sent"))
		}
		if errors.As(err, &away) && away.Why == machine.Away {
			return machines.Answer{}, apperrors.Refuse(503, OutOfReach(t, "it was not sent"))
		}
		return machines.Answer{}, apperrors.Refuse(503, t.Name+" didn't answer in time, so it may or may not have run there: "+
			"check agentctl ls before you try again")
	}
	if a.Code == statusBadRequest && strings.TrimSpace(string(a.Body)) == `{"error":"bad path"}` {
		// A machine older than this call: its forward rule has no such path.
		return machines.Answer{}, apperrors.Refuse(statusBadGateway, OldPeer(t.Name))
	}
	if !PeerCode(a.Code) {
		a.Code = statusBadGateway
	}
	return a, nil
}

// Restart restarts another machine's agent (id is <id>@<tag>) on its own
// conversation, there, for by (ActOn "restart"). It gives the machine's
// name and its answer: its status and the restart's result.
func (s *Service) Restart(ctx context.Context, by access.Caller, id string, force, dry bool) (string, machines.Answer, error) {
	body, _ := json.Marshal(map[string]bool{"force": force, "dry": dry})
	return s.ActOn(ctx, by, id, "restart", body)
}

// ActOn sends a NodeCall for another machine's agent (id is <id>@<tag>;
// rest the call, as "restart" or "handover/export") to that machine, for
// by: now over the link, never into the outbox (a restart or a handover
// hours later would surprise). It gives the machine's name and its
// answer. 503 while the machine is out of reach, or when no answer came
// in time (it may have run); 502 from a machine too old to take it.
func (s *Service) ActOn(ctx context.Context, by access.Caller, id, rest string, body []byte) (string, machines.Answer, error) {
	p := s.parts()
	if !machine.NodeCall(rest) {
		return "", machines.Answer{}, ErrBadPath
	}
	name, localID, ok := "", "", false
	if p.Machines != nil {
		name, localID, ok = p.Machines.RemoteOwner(id)
	}
	if !ok || !model.ValidID(localID) {
		return "", machines.Answer{}, apperrors.With(apperrors.ErrMissing, "no machine of this workspace has the tag in "+id)
	}
	t, ok := s.Lookup(name)
	if !ok {
		return name, machines.Answer{}, NoMachine(name)
	}
	if !t.Reachable {
		return name, machines.Answer{}, apperrors.Refuse(503, OutOfReach(t, "it was not sent"))
	}
	c := machines.Call{
		By:     by.String() + "@" + p.Machines.Self(),
		Scope:  string(by.Scope),
		Method: "POST",
		Path:   "/v1/agents/" + localID + "/" + rest,
		Body:   body,
	}
	a, err := p.Machines.Act(ctx, t.Name, c)
	if err != nil {
		if again, ok := s.Lookup(t.Name); ok && !again.Reachable {
			return name, machines.Answer{}, apperrors.Refuse(503, OutOfReach(again, "it was not sent"))
		}
		return name, machines.Answer{}, apperrors.Refuse(503, t.Name+" didn't answer in time, so it may or may not have run there: "+
			"check agentctl ls before you try again")
	}
	if a.Code == statusBadRequest && strings.TrimSpace(string(a.Body)) == `{"error":"bad path"}` {
		return name, machines.Answer{}, apperrors.Refuse(statusBadGateway, t.Name+" runs an older agents deck that can't do this for another machine: update it")
	}
	if !PeerCode(a.Code) {
		a.Code = statusBadGateway
	}
	return name, a, nil
}

// The statuses Send reads and gives (HTTP's, as the audit log keeps them).
const (
	statusBadRequest = 400
	statusBadGateway = 502
)

// OldPeer says that machine runs an agents deck too old to start or bring
// back agents for another machine.
func OldPeer(name string) string {
	return name + " runs an older agents deck that can't start or bring back agents for another machine: update it"
}

// PeerCode says whether a status another machine answered can be passed on
// as it is: a success, or an error status (400 to 599). Anything else is a
// machine with a bug, or a hostile one, and answers 502.
func PeerCode(code int) bool { return (code >= 200 && code < 300) || (code >= 400 && code < 600) }

// NoMachine is the error for a machine name no machine of the workspace
// has.
func NoMachine(name string) error {
	return apperrors.With(apperrors.ErrMissing, "no machine called "+name+" in this workspace: agentctl machines lists them")
}

// OutOfReach says that t can't be reached, since when, and what became of
// the call (what).
func OutOfReach(t Target, what string) string {
	since := ""
	if !t.AwaySince.IsZero() {
		since = " since " + t.AwaySince.Local().Format("15:04")
	}
	return t.Name + " is out of reach" + since + ", so " + what + ". Try again when " + t.Name + " is back"
}

// Admitted is a call another machine sent, once Admit let it run here:
// who it runs as, the command or query it stands for (named by its route,
// as the bus names it), and the agent and queued prompt it names.
type Admitted struct {
	From    devices.Device // the machine, holding the scope of who asked there
	Route   string         // the command's name: "POST /v1/agents/{id}/prompt"
	AgentID string
	QueueID string // a queue cancel's {qid}; "" for every other call
	// Body is the body to run the call with: a start pinned to this
	// machine (machine.PinHere), else the body as it came.
	Body []byte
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
	switch {
	case ok && machine.NodeCall(rest):
		if c.Method == "POST" { // the bus's command, never the management API's route
			cmd = named(p, nodeCommand(rest))
		}
	case ok:
		cmd = command(p, c.Method, machine.Pattern(rest))
	case machine.DeckCall(c.Method, c.Path):
		self := ""
		if p.Machines != nil {
			self = p.Machines.Self()
		}
		if machine.GoesOn(c.Path, c.Body, self) {
			return Admitted{From: from}, ErrGoesOn
		}
		cmd = named(p, c.Method+" "+c.Path)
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
	body := c.Body
	if p.Machines != nil {
		body = machine.PinHere(c.Path, body, p.Machines.Self())
	}
	return Admitted{From: from, Route: cmd.Name(), AgentID: id, QueueID: machine.QueueID(rest), Body: body}, nil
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
	return named(p, method+" "+"/v1/agents/"+"{id}/"+pattern)
}

// nodeCommand is the bus command a NodeCall stands for.
func nodeCommand(rest string) string {
	switch rest {
	case "restart":
		return agentrestart.AgentRestartCommand{}.Name()
	case "handover/plan":
		return agenthandover.PlanCommand{}.Name()
	case "handover/export":
		return agenthandover.ExportCommand{}.Name()
	case "handover/read":
		return agenthandover.ReadCommand{}.Name()
	case "handover/done":
		return agenthandover.DoneCommand{}.Name()
	}
	return ""
}

// named is the bus's command named name, or nil.
func named(p Parts, name string) bus.Message {
	if p.Commands == nil {
		return nil
	}
	for _, m := range p.Commands() {
		if m.Name() == name {
			return m
		}
	}
	return nil
}
