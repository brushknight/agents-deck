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
	Front   bool // queue only: before the prompts queued earlier
	// Keep, queue only: kept in the queue even when the agent could take it
	// now (a new agent's first prompt, while the agent gets ready). Not
	// part of the API: only a start sets it.
	Keep   bool
	Caller access.Caller // set by the transport
}

func (AgentPromptCommand) Name() string            { return "POST /v1/agents/{id}/prompt" }
func (AgentPromptCommand) Need() access.Scope      { return access.Act }
func (AgentPromptCommand) Surface() access.Surface { return access.Network }
func (c AgentPromptCommand) By() access.Caller     { return c.Caller }
func (c AgentPromptCommand) Agent() string         { return c.AgentID }

// Locked: the bus takes no lock for a prompt; the handler takes the agent's
// lock itself, as the bus would, for the typing only. An agent that has just
// started may need a few seconds before it takes typing, and that wait
// holds no lock; in queue mode a prompt that is only kept goes in the queue
// straight away, whatever holds the agent.
func (c AgentPromptCommand) Locked() bool { return false }
