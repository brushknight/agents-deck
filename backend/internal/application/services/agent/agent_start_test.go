package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// fakeStarter starts and restarts made-up agents; nothing real starts.
type fakeStarter struct {
	created  []controller.CreateOpts
	restarts []string
	idle     []bool
}

func (f *fakeStarter) Create(o controller.CreateOpts) (string, error) {
	f.created = append(f.created, o)
	switch o.Dir {
	case "/work/gone":
		return "", errors.New("no folder /work/gone")
	case "/work/half":
		return "h4lf00", errors.New("started h4lf00, but it quit at once")
	}
	return "n3w0n3", nil
}
func (f *fakeStarter) WaitReady(string, time.Duration) error { return nil }

func (f *fakeStarter) Restart(id string, force, dry bool) model.RestartResult {
	f.restarts = append(f.restarts, id)
	switch {
	case dry:
		return model.RestartResult{ID: id, Result: model.RestartWould}
	case id == "m7q2xd" && !force:
		return model.RestartResult{ID: id, Result: model.RestartSkipped, Reason: "busy: working"}
	case id == "e1x2t3":
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no session to resume"}
	}
	return model.RestartResult{ID: id, Title: "checkout-api", Result: model.RestartStarted}
}

func (f *fakeStarter) RestartIdle(dry bool) []model.RestartResult {
	f.idle = append(f.idle, dry)
	r := model.RestartStarted
	if dry {
		r = model.RestartWould
	}
	return []model.RestartResult{{ID: "k3f9a2", Result: r}, {ID: "m7q2xd", Result: model.RestartSkipped, Reason: "busy: working"}}
}

// fakeProjects is a project list with one project, harbor, whose agents
// start with codex.
type fakeProjects struct {
	controller.ProjectBook
	started []controller.ProjectStartOpts
}

func (f *fakeProjects) StartInProject(project string, o controller.ProjectStartOpts) (controller.ProjectStartedAgent, error) {
	if project != "harbor" {
		return controller.ProjectStartedAgent{}, errors.New("no project called " + project)
	}
	f.started = append(f.started, o)
	tool := o.Tool
	if tool == "" {
		tool = "codex"
	}
	return controller.ProjectStartedAgent{ID: "h4rb0r", Project: "harbor", Folder: "/work/harbor", Tool: tool}, nil
}

var chief = access.Token("chief", "").Holding(access.Admin, access.Network)

func newStartBus(p StartParts) *bus.Bus {
	b := bus.New(nil, nil, nil)
	RegisterStarts(b, NewStarts(func() StartParts { return p }))
	return b
}

func start(b *bus.Bus, c agentstart.AgentStartCommand) (Started, error) {
	c.Caller = chief
	return bus.Send[agentstart.AgentStartCommand, Started](context.Background(), b, c)
}

// Start, restart and restart every idle agent need admin, from either
// side. None waits for an agent's lock: a start has no agent yet, and a
// restart takes the lock itself when it stops the agent.
func TestStarts_Messages(t *testing.T) {
	b := newStartBus(StartParts{})
	got := map[string]string{}
	for _, m := range b.Messages() {
		if m.Need() != access.Admin || m.Surface() != access.Network {
			t.Errorf("%s needs %s on %v", m.Name(), m.Need(), m.Surface())
		}
		_, aimed := m.(bus.Aimed)
		_, unlocked := m.(bus.Unlocked)
		got[m.Name()] = map[bool]string{true: "aimed", false: "not aimed"}[aimed] + map[bool]string{true: ", unlocked", false: ""}[unlocked]
	}
	want := map[string]string{"POST /v1/agents": "not aimed", "mcp restart_agent": "aimed, unlocked", "mcp restart_idle_agents": "not aimed"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	act := access.Token("doer", "").Holding(access.Act, access.Network)
	if _, err := bus.Send[agentstart.AgentStartCommand, Started](context.Background(), b, agentstart.AgentStartCommand{Folder: "/work/new", Caller: act}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("start with act: %v", err)
	}
}

// A restart answers while another action holds the agent (a prompt being
// typed): it only schedules, and the daemon's restart waits its turn.
func TestStarts_RestartDoesntWaitForTheLock(t *testing.T) {
	f := &fakeStarter{}
	b := newStartBus(StartParts{Restarter: f})
	release := b.Locks().Lock("k3f9a2")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err := bus.Send[agentrestart.AgentRestartCommand, Restarted](ctx, b, agentrestart.AgentRestartCommand{AgentID: "k3f9a2", Caller: chief})
	if err != nil || res.Result.Result != model.RestartStarted {
		t.Errorf("%+v %v", res, err)
	}
}

// A start checks what it was given in today's order, and starts nothing
// and writes no line until all of it is right.
func TestStarts_StartChecks(t *testing.T) {
	for _, c := range []struct {
		name string
		p    StartParts
		c    agentstart.AgentStartCommand
		err  string
		kind error
	}{
		{"no starter", StartParts{}, agentstart.AgentStartCommand{}, "starting agents is not available on this service (demo mode)", apperrors.ErrUnavailable},
		{"nothing to start in", StartParts{Starter: &fakeStarter{}}, agentstart.AgentStartCommand{Tool: "vim"}, "give project (from list_projects) or folder", apperrors.ErrInvalid},
		{"tool", StartParts{Starter: &fakeStarter{}}, agentstart.AgentStartCommand{Folder: "/work/new", Tool: "vim", Prompt: "\x00"}, "tool must be claude, codex or shell", apperrors.ErrInvalid},
		{"prompt", StartParts{Starter: &fakeStarter{}}, agentstart.AgentStartCommand{Project: "harbor", Prompt: "a\x00b"}, "the prompt has control characters: only text, newlines and tabs can be typed", nil},
		{"no projects", StartParts{Starter: &fakeStarter{}}, agentstart.AgentStartCommand{Project: "harbor"}, "projects are not available on this service", apperrors.ErrUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := start(newStartBus(c.p), c.c)
			if err == nil || c.err != "" && err.Error() != c.err || c.kind != nil && !errors.Is(err, c.kind) {
				t.Errorf("%v", err)
			}
			if len(res.Lines()) != 0 {
				t.Errorf("lines %+v", res.Lines())
			}
			if f, ok := c.p.Starter.(*fakeStarter); ok && len(f.created) != 0 {
				t.Errorf("started %+v", f.created)
			}
		})
	}
}

// A start in a folder runs claude unless told otherwise; one in a project
// runs the project's tool. Its line names the tool and the agent, and the
// agent is the one it called; a failed start writes what it had.
func TestStarts_Start(t *testing.T) {
	f, book := &fakeStarter{}, &fakeProjects{}
	b := newStartBus(StartParts{Starter: f, Projects: book})
	for _, c := range []struct {
		c    agentstart.AgentStartCommand
		want Started
		line bus.Line
		err  string
	}{
		{agentstart.AgentStartCommand{Folder: "/work/new", Title: "docs", Account: "work"},
			Started{ID: "n3w0n3", Tool: "claude", Folder: "/work/new"}, bus.Line{Action: "start agent", Status: 200, Detail: "claude n3w0n3", To: "n3w0n3"}, ""},
		{agentstart.AgentStartCommand{Folder: "/work/new", Tool: "shell", Prompt: "  "},
			Started{ID: "n3w0n3", Tool: "shell", Folder: "/work/new"}, bus.Line{Action: "start agent", Status: 200, Detail: "shell n3w0n3", To: "n3w0n3"}, ""},
		{agentstart.AgentStartCommand{Project: "harbor", Prompt: "fix it\r\nthen test"},
			Started{ID: "h4rb0r", Tool: "codex", Project: "harbor", Folder: "/work/harbor", Prompt: "fix it\nthen test"}, bus.Line{Action: "start agent", Status: 200, Detail: "codex h4rb0r", To: "h4rb0r"}, ""},
		{agentstart.AgentStartCommand{Project: "nowhere"},
			Started{}, bus.Line{Action: "start agent", Status: 400, Detail: " "}, "no project called nowhere"},
		{agentstart.AgentStartCommand{Folder: "/work/gone"},
			Started{}, bus.Line{Action: "start agent", Status: 400, Detail: "claude "}, "no folder /work/gone"},
		// A start that fails after the agent got an id: the line names it, but
		// a failed start is no call to an agent (no traffic).
		{agentstart.AgentStartCommand{Folder: "/work/half"},
			Started{}, bus.Line{Action: "start agent", Status: 400, Detail: "claude h4lf00"}, "started h4lf00, but it quit at once"},
	} {
		res, err := start(b, c.c)
		if c.err == "" && err != nil || c.err != "" && (err == nil || err.Error() != c.err) {
			t.Errorf("%+v: %v", c.c, err)
		}
		if lines := res.Lines(); len(lines) != 1 || lines[0] != c.line {
			t.Errorf("%+v: lines %+v", c.c, lines)
		}
		res.lines = nil
		if !reflect.DeepEqual(res, c.want) {
			t.Errorf("%+v: %+v", c.c, res)
		}
	}
	want := []controller.CreateOpts{{Dir: "/work/new", Title: "docs", Tool: "claude", Account: "work"}, {Dir: "/work/new", Tool: "shell"}, {Dir: "/work/gone", Tool: "claude"}, {Dir: "/work/half", Tool: "claude"}}
	if !reflect.DeepEqual(f.created, want) {
		t.Errorf("created %+v", f.created)
	}
	if len(book.started) != 1 || book.started[0] != (controller.ProjectStartOpts{}) {
		t.Errorf("in projects %+v", book.started)
	}
}

// A restart writes what it answered: 202 restarting, 409 skipped, 422
// failed, with why; only one under way counts as a call to the agent.
func TestStarts_Restart(t *testing.T) {
	f := &fakeStarter{}
	b := newStartBus(StartParts{Restarter: f})
	for _, c := range []struct {
		id    string
		force bool
		line  bus.Line
	}{
		{"k3f9a2", false, bus.Line{Action: "restart agent k3f9a2", Status: 202, Detail: "restarting", To: "k3f9a2"}},
		{"m7q2xd", false, bus.Line{Action: "restart agent m7q2xd", Status: 409, Detail: "skipped: busy: working"}},
		{"m7q2xd", true, bus.Line{Action: "restart agent m7q2xd", Status: 202, Detail: "restarting", To: "m7q2xd"}},
		{"e1x2t3", false, bus.Line{Action: "restart agent e1x2t3", Status: 422, Detail: "failed: no session to resume"}},
	} {
		res, err := bus.Send[agentrestart.AgentRestartCommand, Restarted](context.Background(), b, agentrestart.AgentRestartCommand{AgentID: c.id, Force: c.force, Caller: chief})
		if err != nil || res.Result.ID != c.id {
			t.Errorf("%s: %+v %v", c.id, res, err)
		}
		if l := res.Lines(); len(l) != 1 || l[0] != c.line {
			t.Errorf("%s: %+v", c.id, l)
		}
	}
	res, err := bus.Send[agentrestart.AgentRestartCommand, Restarted](context.Background(), b, agentrestart.AgentRestartCommand{Caller: chief})
	if err == nil || err.Error() != "agent_id is required (list_agents shows them)" || len(res.Lines()) != 0 {
		t.Errorf("no id: %v %+v", err, res)
	}
	if !reflect.DeepEqual(f.restarts, []string{"k3f9a2", "m7q2xd", "m7q2xd", "e1x2t3"}) {
		t.Errorf("asked %v", f.restarts)
	}
	none := newStartBus(StartParts{})
	if _, err := bus.Send[agentrestart.AgentRestartCommand, Restarted](context.Background(), none, agentrestart.AgentRestartCommand{AgentID: "k3f9a2", Caller: chief}); err == nil ||
		err.Error() != "restarting agents is not available on this service" {
		t.Errorf("no restarter: %v", err)
	}
}

// Restarting every idle agent asks the restarter once, writes a line per
// agent and counts none as a call to it; a dry run asks for a dry run and
// writes nothing.
func TestStarts_RestartIdle(t *testing.T) {
	f := &fakeStarter{}
	b := newStartBus(StartParts{Restarter: f})
	res, err := bus.Send[agentrestart.IdleRestartCommand, IdleRestarted](context.Background(), b, agentrestart.IdleRestartCommand{Caller: chief})
	want := []bus.Line{{Action: "restart agent k3f9a2", Status: 202, Detail: "restarting"}, {Action: "restart agent m7q2xd", Status: 409, Detail: "skipped: busy: working"}}
	if err != nil || len(res.Results) != 2 || !reflect.DeepEqual(res.Lines(), want) {
		t.Errorf("%+v %v", res, err)
	}
	dry, err := bus.Send[agentrestart.IdleRestartCommand, IdleRestarted](context.Background(), b, agentrestart.IdleRestartCommand{DryRun: true, Caller: chief})
	if err != nil || len(dry.Lines()) != 0 || dry.Results[0].Result != model.RestartWould {
		t.Errorf("dry: %+v %v", dry, err)
	}
	if !reflect.DeepEqual(f.idle, []bool{false, true}) || len(f.restarts) != 0 {
		t.Errorf("asked %v %v", f.idle, f.restarts)
	}
}

// A project start needs something that can start agents too: with a
// project list but no Starter (the demo), it is refused before the list
// hears of it, so the transport never waits on a Starter it doesn't have.
func TestStarts_ProjectStartNeedsAStarter(t *testing.T) {
	book := &fakeProjects{}
	res, err := start(newStartBus(StartParts{Projects: book}), agentstart.AgentStartCommand{Project: "harbor", Prompt: "go"})
	if err == nil || err.Error() != "starting agents is not available on this service (demo mode)" || !errors.Is(err, apperrors.ErrUnavailable) {
		t.Errorf("%v", err)
	}
	if len(res.Lines()) != 0 || len(book.started) != 0 {
		t.Errorf("lines %+v, started %+v", res.Lines(), book.started)
	}
}
