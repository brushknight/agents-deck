package agent

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionevent"
)

// Socket runs the unix socket's own commands: a hook's event, and a start
// from the CLI. Both work on this computer only, and neither has ever
// written an audit line: a hook comes several times a turn, and agentctl
// new is this computer's own user at the keyboard.
type Socket struct {
	local func() controller.LocalController
}

// NewSocket is the service over the controller local gives when a command
// runs: the one the unix socket was built with (nil: none).
func NewSocket(local func() controller.LocalController) *Socket { return &Socket{local: local} }

// RegisterSocket puts the socket's commands on b.
func RegisterSocket(b *bus.Bus, s *Socket) {
	bus.Register(b, s.SessionEvent)
	bus.Register(b, s.StartLocal)
}

// Unaudited is the result of a command that writes no audit line, done or
// failed (bus.Reported with no lines). A refusal is still audited.
type Unaudited struct{}

// Lines: none.
func (Unaudited) Lines() []bus.Line { return nil }

// LocalStarted is the agent a start from the CLI started. It writes no
// audit line.
type LocalStarted struct {
	ID string
}

// Lines: none.
func (LocalStarted) Lines() []bus.Line { return nil }

var errNoSocket = apperrors.With(apperrors.ErrUnavailable, "this service has no controller for the unix socket")

// SessionEvent folds one hook payload into its agent, at once: it waits
// for no lock, so hooks are folded in the order they come.
func (s *Socket) SessionEvent(_ context.Context, c sessionevent.SessionEventCommand) (Unaudited, error) {
	lc := s.local()
	if lc == nil {
		return Unaudited{}, errNoSocket
	}
	return Unaudited{}, lc.Hook(c.AgentID, c.Body)
}

// StartLocal starts a new agent as the CLI asked, with every option it
// has; the controller checks them.
func (s *Socket) StartLocal(_ context.Context, c agentstart.LocalStartCommand) (LocalStarted, error) {
	lc := s.local()
	if lc == nil {
		return LocalStarted{}, errNoSocket
	}
	id, err := lc.Create(controller.CreateOpts{Dir: c.Folder, Title: c.Title, Tool: c.Tool, Account: c.Account,
		Speed: c.Speed, Patience: c.Patience})
	if err != nil {
		return LocalStarted{}, err
	}
	return LocalStarted{ID: id}, nil
}
