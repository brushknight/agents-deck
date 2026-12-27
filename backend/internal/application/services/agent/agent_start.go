package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// StartParts is what start and restart work on: what can start agents,
// restart them, and the project list a start can pick a folder from. Each
// is nil where this service can't do it (the demo can't start agents).
type StartParts struct {
	Starter   controller.Starter
	Restarter controller.Restarter
	Projects  controller.ProjectBook
	// Machines is the workspace a start can go to another machine of
	// (multi-node); nil: this machine is in no workspace.
	Machines Machines
	// Placement is the workspace's rules for where new agents of a project
	// start (domain/placement); nil: none.
	Placement func() placement.Rules
	// Load is how many agents run on each machine, by name (this one's
	// too); nil: not known, so all count as none.
	Load func() map[string]int
	// First sends a new agent here its first prompt as by's, once it is
	// ready, after the start answered (a start with SendFirst); nil: no
	// prompts here, so such a start keeps none.
	First func(id, text string, by access.Caller)
	// RestartOn restarts another machine's agent (<id>@<tag>) there, over
	// the node link (multi-node); nil: this machine is in no workspace.
	RestartOn RestartOn
}

// RestartOn restarts another machine's agent (id is <id>@<tag>) there for
// by, now or not at all, and gives that machine's result, cleaned. Its
// error carries the status: 503 out of reach, 404 no such machine.
type RestartOn func(ctx context.Context, by access.Caller, id string, force, dry bool) (model.RestartResult, error)

// restartElsewhere restarts an agent another machine runs (an id with a
// machine tag), with on: never for a call another machine sent (it never
// goes on to a third machine), and only in a workspace.
func restartElsewhere(ctx context.Context, on RestartOn, by access.Caller, id string, force, dry bool) (model.RestartResult, error) {
	if by.FromMachine {
		return model.RestartResult{}, errGoesOn
	}
	if on == nil {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}, nil
	}
	return on(ctx, by, id, force, dry)
}

// Machines is what a start or a restore on another machine of the
// workspace needs: the machine service, multi-node.
type Machines interface {
	// Self is this machine's name; "" when it is in no workspace.
	Self() string
	// Where is the machine of the workspace name names (its name or tag,
	// any case); ok false for a name no other machine has.
	Where(name string) (Machine, bool)
	// Send sends one of the API's calls for a whole machine there for by,
	// now, and gives its status and body; an error when it could not go
	// (out of reach, no answer) or isn't one of those calls.
	Send(ctx context.Context, by access.Caller, machine, method, path string, body []byte) (code int, out []byte, err error)
}

// Machine is another machine of the workspace as a start sees it.
type Machine struct {
	Name, Tag string
	Reachable bool
	AwaySince time.Time
}

// Starts runs start and restart. The bus has checked the caller; neither
// waits for an agent's lock (see agentrestart).
type Starts struct {
	parts func() StartParts
}

// NewStarts is the service over the parts parts gives when a command runs.
func NewStarts(parts func() StartParts) *Starts { return &Starts{parts: parts} }

// RegisterStarts puts start and restart on b.
func RegisterStarts(b *bus.Bus, s *Starts) {
	bus.Register(b, s.Start)
	bus.Register(b, s.Restart)
	bus.Register(b, s.RestartIdle)
}

// The audit log's statuses for start, restart and projects, as they have
// always been written.
const (
	statusOK         = 200
	statusAccepted   = 202
	statusBadRequest = 400
	statusConflict   = 409
	statusFailed     = 422

	statusBadGateway  = 502
	statusUnavailable = 503
)

// Started is the agent a start started, and its audit line.
type Started struct {
	ID      string // <id>@<tag> for an agent on another machine
	Tool    string
	Project string // the project's name; "" for none
	Folder  string // where it works, as its machine names it
	// Prompt is the first prompt, checked, for the transport to send; ""
	// for none, or when the start sends it itself (Prompted).
	Prompt string
	// Prompted: the start sends the first prompt itself (SendFirst, or the
	// other machine does).
	Prompted bool
	// Machine is the other machine it runs on; "" for this one.
	Machine string
	// Why says why it started on that machine, when no machine was named
	// for it (domain/placement); "" otherwise.
	Why   string
	lines []bus.Line
}

// Lines: one line once it tried to start an agent, none when it stopped
// before (a wrong argument, nothing to start with).
func (s Started) Lines() []bus.Line { return s.lines }

// Start starts a new agent in a folder, or in one of a project's folders
// with the project's tool and account unless the command picks others. It
// checks the first prompt before it starts anything; the transport types
// it in once the agent is ready.
func (s *Starts) Start(ctx context.Context, c agentstart.AgentStartCommand) (Started, error) {
	p := s.parts()
	if p.Starter == nil && c.Machine == "" && p.Machines == nil {
		return Started{}, apperrors.With(apperrors.ErrUnavailable, "starting agents is not available on this service (demo mode)")
	}
	if c.Project == "" && c.Folder == "" {
		return Started{}, apperrors.With(apperrors.ErrInvalid, "give project (from list_projects) or folder")
	}
	// A full path for this machine's system, or one that starts at a root
	// (/work/shop): another machine may run a different one.
	if c.Project == "" && !filepath.IsAbs(c.Folder) && !strings.HasPrefix(c.Folder, "/") {
		// A relative folder would be read from wherever the service runs.
		return Started{}, apperrors.With(apperrors.ErrInvalid, "folder must be a full path, as the machine it runs on names it: "+c.Folder)
	}
	tool := c.Tool
	switch tool {
	case "", "claude", "codex", "shell":
	default:
		return Started{}, apperrors.With(apperrors.ErrInvalid, "tool must be claude, codex or shell")
	}
	first := ""
	if strings.TrimSpace(c.Prompt) != "" {
		t, err := prompt.NewText(c.Prompt)
		if err != nil {
			return Started{}, err
		}
		first = string(t)
	}
	on, why, err := where(p, c)
	if err != nil {
		return Started{}, err
	}
	if on.Name != "" && c.Caller.FromMachine {
		// Sent by another machine: it runs here or not at all.
		return Started{}, errGoesOn
	}
	if on.Name != "" {
		out, err := startOn(ctx, p, on, c, first)
		if why != "" && len(out.lines) > 0 {
			out.lines[0].Detail += " (" + why + ")"
		}
		if err == nil {
			out.Why = why
		}
		return out, err
	}
	if p.Starter == nil {
		return Started{}, apperrors.With(apperrors.ErrUnavailable, "starting agents is not available on this service (demo mode)")
	}
	var id, folder, proj string
	if c.Project != "" {
		if p.Projects == nil {
			return Started{}, errNoProjects
		}
		var started controller.ProjectStartedAgent
		started, err = p.Projects.StartInProject(c.Project, controller.ProjectStartOpts{Folder: c.Folder, Tool: tool, Account: c.Account, Title: c.Title})
		id, tool, folder, proj = started.ID, started.Tool, started.Folder, started.Project
	} else {
		if tool == "" {
			tool = "claude"
		}
		folder = c.Folder
		id, err = p.Starter.Create(controller.CreateOpts{Dir: c.Folder, Title: c.Title, Tool: tool, Account: c.Account})
	}
	line := bus.Line{Action: "start agent", Status: statusOK, Detail: tool + " " + id}
	if why != "" {
		line.Detail += " (" + why + ")"
	}
	if err != nil {
		line.Status = statusBadRequest
		return Started{lines: []bus.Line{line}}, err
	}
	line.To = id
	out := Started{ID: id, Tool: tool, Project: proj, Folder: folder, Prompt: first, Why: why, lines: []bus.Line{line}}
	if c.SendFirst && first != "" && p.First != nil {
		p.First(id, first, c.Caller)
		out.Prompt, out.Prompted = "", true
	}
	return out, nil
}

// where is the other machine a start goes to, and why when no machine
// was named: the one the start names; else, for a project, the machine
// the placement rules pick among those with the folder asked for (or any
// of its folders), this one among them (domain/placement). Zero: here. A
// project whose machines with a folder are all out of reach is refused,
// naming them and since when. A start another machine sent runs here,
// whatever the rules say: it never goes on to a third machine.
func where(p StartParts, c agentstart.AgentStartCommand) (Machine, string, error) {
	if c.Machine != "" {
		if p.Machines == nil || p.Machines.Self() == "" {
			return Machine{}, "", apperrors.With(apperrors.ErrMissing, "no machine called "+c.Machine+": this machine is in no workspace")
		}
		if strings.EqualFold(c.Machine, p.Machines.Self()) {
			return Machine{}, "", nil
		}
		m, ok := p.Machines.Where(c.Machine)
		if !ok {
			return Machine{}, "", apperrors.With(apperrors.ErrMissing, "no machine called "+c.Machine+" in this workspace: agentctl machines lists them")
		}
		if m.Name == p.Machines.Self() {
			return Machine{}, "", nil // this machine, by a tag the others give it
		}
		return m, "", nil
	}
	if c.Project == "" || p.Projects == nil || p.Machines == nil || p.Machines.Self() == "" {
		return Machine{}, "", nil
	}
	info, ok := p.Projects.FindProject(c.Project)
	if !ok {
		return Machine{}, "", nil // the start here says there is no such project
	}
	self := p.Machines.Self()
	same := func(f string) bool { return c.Folder == "" || filepath.Clean(f) == filepath.Clean(c.Folder) }
	var load map[string]int
	if p.Load != nil {
		load = p.Load()
	}
	here := placement.Machine{Name: self, Self: true, Reachable: true, Agents: load[self]}
	for _, f := range info.Folders {
		here.Folder = here.Folder || same(f)
	}
	cands := []placement.Machine{here}
	known := map[string]Machine{}
	for _, f := range info.Elsewhere {
		if !same(f.Folder) || f.Machine == self {
			continue
		}
		if _, seen := known[f.Machine]; seen {
			continue
		}
		m, ok := p.Machines.Where(f.Machine)
		if !ok || m.Name == self {
			continue // no longer in the workspace
		}
		known[m.Name] = m
		cands = append(cands, placement.Machine{Name: m.Name, Reachable: m.Reachable, AwaySince: m.AwaySince, Folder: true, Agents: load[m.Name]})
	}
	if c.Caller.FromMachine {
		// Sent by another machine: here, whatever the rules say; a project
		// with a folder only on other machines is refused (never sent on).
		if !here.Folder && len(cands) > 1 {
			return Machine{}, "", errGoesOn
		}
		return Machine{}, "", nil
	}
	var rules placement.Rules
	if p.Placement != nil {
		rules = p.Placement()
	}
	choice, err := placement.Choose(info.Name, info.Tags, rules, cands)
	if err != nil {
		var r *placement.Refused
		if errors.As(err, &r) {
			return Machine{}, "", apperrors.Refuse(statusUnavailable, r.Error())
		}
		return Machine{}, "", err
	}
	if choice.Machine == "" || choice.Self {
		return Machine{}, choice.Why, nil
	}
	return known[choice.Machine], choice.Why, nil
}

// startOn starts the agent on machine m: the same start, sent there with
// who asked and their scope, never into the outbox. m types in the first
// prompt itself once the agent is ready. The agent's id here is
// <id>@<tag>.
func startOn(ctx context.Context, p StartParts, m Machine, c agentstart.AgentStartCommand, first string) (Started, error) {
	body, _ := json.Marshal(map[string]string{"project": c.Project, "folder": c.Folder, "tool": c.Tool,
		"account": c.Account, "title": c.Title, "prompt": first})
	line := bus.Line{Action: "start agent", Status: statusAccepted, Detail: "on " + m.Name}
	code, out, err := p.Machines.Send(ctx, c.Caller, m.Name, "POST", "/v1/agents", body)
	if err == nil && code >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(out, &e)
		if e.Error == "" {
			e.Error = m.Name + " refused it (" + strconv.Itoa(code) + ")"
		}
		err = apperrors.Refuse(code, e.Error)
	}
	if err != nil {
		line.Status = statusOf(err)
		line.Detail += ": " + err.Error()
		return Started{lines: []bus.Line{line}}, err
	}
	var r struct {
		ID, Tool, Project, Folder string
		Prompted                  bool
	}
	if json.Unmarshal(out, &r) != nil || r.ID == "" {
		err := apperrors.Refuse(statusBadGateway, m.Name+" started something, but its answer doesn't say what: check agentctl ls")
		line.Status, line.Detail = statusBadGateway, line.Detail+": no agent in the answer"
		return Started{lines: []bus.Line{line}}, err
	}
	id := r.ID + "@" + m.Tag
	line.Detail, line.To = r.Tool+" "+id+" on "+m.Name, id
	return Started{ID: id, Tool: r.Tool, Project: r.Project, Folder: r.Folder, Prompted: r.Prompted, Machine: m.Name,
		lines: []bus.Line{line}}, nil
}

// statusOf is an error's status for the audit line: a refusal's own, else
// 400.
func statusOf(err error) int {
	var r *apperrors.Refusal
	if errors.As(err, &r) {
		return r.Status
	}
	if errors.Is(err, apperrors.ErrMissing) {
		return 404
	}
	return statusBadRequest
}

// errGoesOn: a call another machine sent runs on this machine only, never
// on a third one (the machine service's ErrGoesOn, in the same words).
var errGoesOn = apperrors.With(apperrors.ErrInvalid, "a call from another machine runs only here: it never goes on to a third machine")

var errNoProjects = apperrors.With(apperrors.ErrUnavailable, "projects are not available on this service")

// Restarted is one restart's answer, and its audit line.
type Restarted struct {
	Result model.RestartResult
	lines  []bus.Line
}

// Lines: the answer, once it asked for the restart.
func (r Restarted) Lines() []bus.Line { return r.lines }

// Restart restarts one agent on its own conversation. It answers at once:
// restarting, skipped or failed, and why.
//
// An agent of another machine (<id>@<tag>) restarts there: the machine
// service sends it over the node link and writes the forward's line, so
// none is written here.
func (s *Starts) Restart(ctx context.Context, c agentrestart.AgentRestartCommand) (Restarted, error) {
	p := s.parts()
	if c.AgentID == "" {
		return Restarted{}, apperrors.With(apperrors.ErrInvalid, "agent_id is required (list_agents shows them)")
	}
	if strings.Contains(c.AgentID, "@") {
		res, err := restartElsewhere(ctx, p.RestartOn, c.Caller, c.AgentID, c.Force, c.Dry)
		return Restarted{Result: res}, err
	}
	r := p.Restarter
	if r == nil {
		return Restarted{}, errNoRestarts
	}
	res := r.Restart(c.AgentID, c.Force, c.Dry)
	if c.Dry {
		return Restarted{Result: res}, nil
	}
	return Restarted{Result: res, lines: []bus.Line{restartLine(res, c.AgentID)}}, nil
}

// IdleRestarted is a restart of every idle agent: each agent's answer, and
// a line for each unless it was a dry run.
type IdleRestarted struct {
	Results []model.RestartResult
	lines   []bus.Line
}

// Lines: one per agent; none for a dry run, which changes nothing.
func (r IdleRestarted) Lines() []bus.Line { return r.lines }

// RestartIdle restarts every idle agent the deck can restart, one at a
// time; with DryRun, it only says what would happen.
func (s *Starts) RestartIdle(_ context.Context, c agentrestart.IdleRestartCommand) (IdleRestarted, error) {
	r := s.parts().Restarter
	if r == nil {
		return IdleRestarted{}, errNoRestarts
	}
	out := IdleRestarted{Results: r.RestartIdle(c.DryRun)}
	if !c.DryRun {
		for _, res := range out.Results {
			out.lines = append(out.lines, restartLine(res, ""))
		}
	}
	return out, nil
}

var errNoRestarts = apperrors.With(apperrors.ErrUnavailable, "restarting agents is not available on this service")

// restartLine is a restart's audit line: who asked for which restart, and
// what it answered (the daemon writes the outcome again when it finishes).
// A restart under way counts as a call to to, the agent asked for ("": a
// restart of every idle agent, which never did).
func restartLine(res model.RestartResult, to string) bus.Line {
	l := bus.Line{Action: "restart agent " + res.ID, Status: statusAccepted, Detail: res.Result}
	switch res.Result {
	case model.RestartSkipped:
		l.Status = statusConflict
	case model.RestartFailed:
		l.Status = statusFailed
	}
	if res.Reason != "" {
		l.Detail += ": " + res.Reason
	}
	if res.Result == model.RestartStarted {
		l.To = to
	}
	return l
}
