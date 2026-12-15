// Package agentget is the query for one agent, as its caller sees the deck.
package agentget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentGetQuery asks for agent AgentID as Caller sees the deck: an agent
// the magic trick hides from it is not there. It is what MCP's get_agent
// reads. The web API has no route of its own for it, so the API's bus
// doesn't carry it yet: MCP puts it there when its tools ask the bus.
type AgentGetQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (AgentGetQuery) Name() string            { return "GET /v1/agents/{id}" }
func (AgentGetQuery) Need() access.Scope      { return access.View }
func (AgentGetQuery) Surface() access.Surface { return access.Network }
func (c AgentGetQuery) By() access.Caller     { return c.Caller }

// Agent is the agent it asks about.
func (c AgentGetQuery) Agent() string { return c.AgentID }
