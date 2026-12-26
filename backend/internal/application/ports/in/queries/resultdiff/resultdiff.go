// Package resultdiff is the query for an agent's changes: its folder's
// diff against the last commit, on whichever machine it runs.
package resultdiff

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ResultDiffQuery asks for agent AgentID's diff. It needs act: a diff
// holds the code itself, more than the deck shows.
type ResultDiffQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (ResultDiffQuery) Name() string            { return "GET /v1/agents/{id}/result/diff" }
func (ResultDiffQuery) Need() access.Scope      { return access.Act }
func (ResultDiffQuery) Surface() access.Surface { return access.Network }
func (c ResultDiffQuery) By() access.Caller     { return c.Caller }
func (c ResultDiffQuery) Agent() string         { return c.AgentID }

// Unlocked: a read never waits for the agent, nor holds it.
func (ResultDiffQuery) Unlocked() {}
