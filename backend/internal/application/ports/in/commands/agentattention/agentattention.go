// Package agentattention is the command that moves an agent that needs you to another spot on the Needs you screen.
package agentattention

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentAttentionCommand moves an agent that needs you to another spot on the Needs you screen.
type AgentAttentionCommand struct {
	AgentID string
	Spot    int           // the spot on the Needs you screen, 1 to 16
	Caller  access.Caller // set by the transport
}

func (AgentAttentionCommand) Name() string            { return "POST /v1/agents/{id}/attention" }
func (AgentAttentionCommand) Need() access.Scope      { return access.Act }
func (AgentAttentionCommand) Surface() access.Surface { return access.Network }
func (c AgentAttentionCommand) By() access.Caller     { return c.Caller }
func (c AgentAttentionCommand) Agent() string         { return c.AgentID }

// Unlocked: it changes the deck, not what the agent does, so it never
// waits for a prompt or a restart to finish.
func (AgentAttentionCommand) Unlocked() {}
