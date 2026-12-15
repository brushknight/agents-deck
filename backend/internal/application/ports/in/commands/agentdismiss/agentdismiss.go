// Package agentdismiss is the command that takes an agent off the deck (a session the deck started ends).
package agentdismiss

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentDismissCommand takes an agent off the deck (a session the deck started ends).
type AgentDismissCommand struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (AgentDismissCommand) Name() string            { return "POST /v1/agents/{id}/dismiss" }
func (AgentDismissCommand) Need() access.Scope      { return access.Admin }
func (AgentDismissCommand) Surface() access.Surface { return access.Network }
func (c AgentDismissCommand) By() access.Caller     { return c.Caller }
func (c AgentDismissCommand) Agent() string         { return c.AgentID }
