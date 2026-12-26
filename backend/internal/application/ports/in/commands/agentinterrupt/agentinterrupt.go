// Package agentinterrupt is the command that stops an agent's current turn.
package agentinterrupt

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentInterruptCommand stops an agent's current turn.
type AgentInterruptCommand struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (AgentInterruptCommand) Name() string            { return "POST /v1/agents/{id}/interrupt" }
func (AgentInterruptCommand) Need() access.Scope      { return access.Act }
func (AgentInterruptCommand) Surface() access.Surface { return access.Network }
func (c AgentInterruptCommand) By() access.Caller     { return c.Caller }
func (c AgentInterruptCommand) Agent() string         { return c.AgentID }
