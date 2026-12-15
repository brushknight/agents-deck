// Package agenthandoff is the command that continues an agent's Claude session in another account.
package agenthandoff

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentHandoffCommand continues an agent's Claude session in another account.
type AgentHandoffCommand struct {
	AgentID string
	Account string        // the Claude account it continues in
	Caller  access.Caller // set by the transport
}

func (AgentHandoffCommand) Name() string            { return "POST /v1/agents/{id}/handoff" }
func (AgentHandoffCommand) Need() access.Scope      { return access.Admin }
func (AgentHandoffCommand) Surface() access.Surface { return access.Network }
func (c AgentHandoffCommand) By() access.Caller     { return c.Caller }
func (c AgentHandoffCommand) Agent() string         { return c.AgentID }
