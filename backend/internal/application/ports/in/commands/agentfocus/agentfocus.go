// Package agentfocus is the command that shows an agent's terminal on the Mac.
package agentfocus

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentFocusCommand shows an agent's terminal on the Mac.
type AgentFocusCommand struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (AgentFocusCommand) Name() string            { return "POST /v1/agents/{id}/focus" }
func (AgentFocusCommand) Need() access.Scope      { return access.Act }
func (AgentFocusCommand) Surface() access.Surface { return access.Network }
func (c AgentFocusCommand) By() access.Caller     { return c.Caller }
func (c AgentFocusCommand) Agent() string         { return c.AgentID }

// Unlocked: raising a window types nothing, so it never waits for a prompt
// or a restart to finish.
func (AgentFocusCommand) Unlocked() {}
