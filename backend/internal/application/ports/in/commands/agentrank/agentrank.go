// Package agentrank is the command that sets an agent's rank.
package agentrank

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentRankCommand gives agent AgentID the rank Rank (0 to 100).
type AgentRankCommand struct {
	AgentID string
	Rank    int
	Caller  access.Caller // set by the transport
}

func (AgentRankCommand) Name() string            { return "PUT /v1/agents/{id}/rank" }
func (AgentRankCommand) Need() access.Scope      { return access.Admin }
func (AgentRankCommand) Surface() access.Surface { return access.Network }
func (c AgentRankCommand) By() access.Caller     { return c.Caller }
func (c AgentRankCommand) Agent() string         { return c.AgentID }

// Unlocked: a rank changes the agent map and who may change what, not
// what the agent does or types.
func (AgentRankCommand) Unlocked() {}
