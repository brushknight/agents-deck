// Package agentprompt is the command that sends an agent a prompt: typed in
// now (after an interrupt, if asked), typed ahead into the tool's own queue,
// or kept in the deck's queue until the agent's turn ends.
package agentprompt

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// AgentPromptCommand sends an agent a prompt. Text is already checked
// (prompt.NewText); Mode is valid.
type AgentPromptCommand struct {
	AgentID string
	Text    string
	Mode    prompt.SendMode
	Front   bool          // queue only: before the prompts queued earlier
	Caller  access.Caller // set by the transport
}

func (AgentPromptCommand) Name() string            { return "POST /v1/agents/{id}/prompt" }
func (AgentPromptCommand) Need() access.Scope      { return access.Act }
func (AgentPromptCommand) Surface() access.Surface { return access.Network }
func (c AgentPromptCommand) By() access.Caller     { return c.Caller }
func (c AgentPromptCommand) Agent() string         { return c.AgentID }

// Locked: every mode waits for the agent's lock but queue, which takes it
// only to type a prompt in at once: a prompt that is only kept goes in the
// queue straight away, whatever holds the agent.
func (c AgentPromptCommand) Locked() bool { return c.Mode != prompt.Queue }
