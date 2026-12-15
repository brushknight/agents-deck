// Package agentanswer is the command that answers the question an agent asks.
package agentanswer

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentAnswerCommand answers the question an agent asks.
type AgentAnswerCommand struct {
	AgentID  string
	PromptID string        // the question it answers: a newer one makes it stale
	Key      string        // the option chosen
	Caller   access.Caller // set by the transport
}

func (AgentAnswerCommand) Name() string            { return "POST /v1/agents/{id}/answer" }
func (AgentAnswerCommand) Need() access.Scope      { return access.Act }
func (AgentAnswerCommand) Surface() access.Surface { return access.Network }
func (c AgentAnswerCommand) By() access.Caller     { return c.Caller }
func (c AgentAnswerCommand) Agent() string         { return c.AgentID }
