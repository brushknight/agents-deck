package agent

import (
	"context"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/restartget"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The management API's restarts (the Settings page and agentctl restart):
// one agent, every idle one, and how an agent's latest restart went. Each
// needs admin and is marked Local. The answer is the restart's own result;
// the API turns it into its status (202 restarting, 409 skipped, ...).

// RegisterRestartPage puts the page's restarts on b, over the restarts
// log gives when a command runs (nil: this service can't restart agents).
//
// on restarts another machine's agent (<id>@<tag>) there; nil: none.
func RegisterRestartPage(b *bus.Bus, log func() controller.RestartLog, on func() RestartOn) {
	p := restartPage{log, on}
	bus.Register(b, p.restart)
	bus.Register(b, p.idle)
	bus.Register(b, p.status)
}

type restartPage struct {
	log func() controller.RestartLog
	on  func() RestartOn
}

var errNoPageRestarts = apperrors.Refuse(501, "restarting agents isn't available here")

// restart schedules one agent's restart, or with Dry says what would
// happen. It answers at once.
func (p restartPage) restart(ctx context.Context, c agentrestart.AgentRestartPageCommand) (model.RestartResult, error) {
	if strings.Contains(c.AgentID, "@") {
		var on RestartOn
		if p.on != nil {
			on = p.on()
		}
		return restartElsewhere(ctx, on, c.Caller, c.AgentID, c.Force, c.Dry)
	}
	r := p.log()
	if r == nil {
		return model.RestartResult{}, errNoPageRestarts
	}
	return r.Restart(c.AgentID, c.Force, c.Dry), nil
}

// Idle is each agent's answer to a restart of every idle one.
type Idle struct {
	Results []model.RestartResult `json:"results"`
}

func (p restartPage) idle(_ context.Context, c agentrestart.IdleRestartPageCommand) (Idle, error) {
	r := p.log()
	if r == nil {
		return Idle{}, errNoPageRestarts
	}
	return Idle{Results: r.RestartIdle(c.DryRun)}, nil
}

// status is the agent's latest restart; one that never restarted answers
// with its id and no result.
func (p restartPage) status(_ context.Context, q restartget.RestartGetQuery) (model.RestartResult, error) {
	r := p.log()
	if r == nil {
		return model.RestartResult{}, errNoPageRestarts
	}
	res := r.RestartStatus(q.AgentID)
	if res.ID == "" {
		res = model.RestartResult{ID: q.AgentID}
	}
	return res, nil
}
