// Package agentresume is the command that starts an exited Claude agent again on its conversation.
package agentresume

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentResumeCommand starts an exited Claude agent again on its conversation.
type AgentResumeCommand struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (AgentResumeCommand) Name() string            { return "POST /v1/agents/{id}/resume" }
func (AgentResumeCommand) Need() access.Scope      { return access.Admin }
func (AgentResumeCommand) Surface() access.Surface { return access.Network }
func (c AgentResumeCommand) By() access.Caller     { return c.Caller }
func (c AgentResumeCommand) Agent() string         { return c.AgentID }
