// Package resultget is the query for what an agent left: its folder's git
// state and its last answer, on whichever machine it runs.
package resultget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ResultGetQuery asks for agent AgentID's results summary.
type ResultGetQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (ResultGetQuery) Name() string            { return "GET /v1/agents/{id}/result" }
func (ResultGetQuery) Need() access.Scope      { return access.View }
func (ResultGetQuery) Surface() access.Surface { return access.Network }
func (c ResultGetQuery) By() access.Caller     { return c.Caller }
func (c ResultGetQuery) Agent() string         { return c.AgentID }

// Unlocked: a read never waits for the agent, nor holds it.
func (ResultGetQuery) Unlocked() {}
