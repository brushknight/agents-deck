// Package agentmove is the command that moves an agent to another slot on the deck.
package agentmove

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentMoveCommand moves an agent to another slot on the deck.
type AgentMoveCommand struct {
	AgentID string
	Slot    int           // the deck slot, 0 to 255
	Caller  access.Caller // set by the transport
}

func (AgentMoveCommand) Name() string            { return "POST /v1/agents/{id}/move" }
func (AgentMoveCommand) Need() access.Scope      { return access.Act }
func (AgentMoveCommand) Surface() access.Surface { return access.Network }
func (c AgentMoveCommand) By() access.Caller     { return c.Caller }
func (c AgentMoveCommand) Agent() string         { return c.AgentID }

// Unlocked: it changes the deck, not what the agent does, so it never
// waits for a prompt or a restart to finish.
func (AgentMoveCommand) Unlocked() {}
