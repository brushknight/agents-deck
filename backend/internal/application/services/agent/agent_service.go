// Package agent is the service behind the agent commands: answer, interrupt,
// focus, dismiss and resume. The bus has already checked the caller and
// holds the agent's lock when a method runs. For now each method hands the
// command to the controller (the live daemon or the demo); the rules move
// in here as the daemon is taken apart.
package agent

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentresume"
)

// Done is what a command that only acts returns.
type Done = struct{}

// Service runs the agent commands.
type Service struct {
	ctl controller.Controller
}

// NewService is the service over ctl.
func NewService(ctl controller.Controller) *Service { return &Service{ctl: ctl} }

// Register puts every agent command on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Answer)
	bus.Register(b, s.Interrupt)
	bus.Register(b, s.Focus)
	bus.Register(b, s.Dismiss)
	bus.Register(b, s.Resume)
}

// Answer types the chosen option into the agent's terminal.
func (s *Service) Answer(_ context.Context, c agentanswer.AgentAnswerCommand) (Done, error) {
	return Done{}, s.ctl.Answer(c.AgentID, c.PromptID, c.Key)
}

// Interrupt stops the agent's current turn.
func (s *Service) Interrupt(_ context.Context, c agentinterrupt.AgentInterruptCommand) (Done, error) {
	return Done{}, s.ctl.Interrupt(c.AgentID)
}

// Focus shows the agent's terminal on the Mac.
func (s *Service) Focus(_ context.Context, c agentfocus.AgentFocusCommand) (Done, error) {
	return Done{}, s.ctl.Focus(c.AgentID)
}

// Dismiss takes the agent off the deck.
func (s *Service) Dismiss(_ context.Context, c agentdismiss.AgentDismissCommand) (Done, error) {
	return Done{}, s.ctl.Dismiss(c.AgentID)
}

// Resume starts an exited Claude agent again on its conversation.
func (s *Service) Resume(_ context.Context, c agentresume.AgentResumeCommand) (Done, error) {
	return Done{}, s.ctl.Resume(c.AgentID)
}
