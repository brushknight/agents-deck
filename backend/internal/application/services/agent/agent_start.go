package agent

import (
	"context"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// StartParts is what start and restart work on: what can start agents,
// restart them, and the project list a start can pick a folder from. Each
// is nil where this service can't do it (the demo can't start agents).
type StartParts struct {
	Starter   controller.Starter
	Restarter controller.Restarter
	Projects  controller.ProjectBook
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
)

// Started is the agent a start started, and its audit line.
type Started struct {
	ID     string
	Tool   string
	Prompt string // the first prompt, checked; "" for none
	lines  []bus.Line
}

// Lines: one line once it tried to start an agent, none when it stopped
// before (a wrong argument, nothing to start with).
func (s Started) Lines() []bus.Line { return s.lines }

// Start starts a new agent in a folder, or in one of a project's folders
// with the project's tool and account unless the command picks others. It
// checks the first prompt before it starts anything; the transport types
// it in once the agent is ready.
func (s *Starts) Start(_ context.Context, c agentstart.AgentStartCommand) (Started, error) {
	p := s.parts()
	if p.Starter == nil {
		return Started{}, apperrors.With(apperrors.ErrUnavailable, "starting agents is not available on this service (demo mode)")
	}
	if c.Project == "" && c.Folder == "" {
		return Started{}, apperrors.With(apperrors.ErrInvalid, "give project (from list_projects) or folder")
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
	var id string
	var err error
	if c.Project != "" {
		if p.Projects == nil {
			return Started{}, errNoProjects
		}
		var started controller.ProjectStartedAgent
		started, err = p.Projects.StartInProject(c.Project, controller.ProjectStartOpts{Folder: c.Folder, Tool: tool, Account: c.Account, Title: c.Title})
		id, tool = started.ID, started.Tool
	} else {
		if tool == "" {
			tool = "claude"
		}
		id, err = p.Starter.Create(controller.CreateOpts{Dir: c.Folder, Title: c.Title, Tool: tool, Account: c.Account})
	}
	line := bus.Line{Action: "start agent", Status: statusOK, Detail: tool + " " + id}
	if err != nil {
		line.Status = statusBadRequest
		return Started{lines: []bus.Line{line}}, err
	}
	line.To = id
	return Started{ID: id, Tool: tool, Prompt: first, lines: []bus.Line{line}}, nil
}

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
func (s *Starts) Restart(_ context.Context, c agentrestart.AgentRestartCommand) (Restarted, error) {
	r := s.parts().Restarter
	if r == nil {
		return Restarted{}, errNoRestarts
	}
	if c.AgentID == "" {
		return Restarted{}, apperrors.With(apperrors.ErrInvalid, "agent_id is required (list_agents shows them)")
	}
	res := r.Restart(c.AgentID, c.Force, false)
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
