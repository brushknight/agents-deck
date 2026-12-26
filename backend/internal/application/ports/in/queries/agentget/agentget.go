// Package agentget is the query for one agent, as its caller sees the deck.
package agentget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentGetQuery asks for agent AgentID as Caller sees the deck: an agent
// the magic trick hides from it is not there. It is what MCP's get_agent
// reads.
type AgentGetQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

// Name: it has no route of its own. It reads what GET /v1/state gives the
// caller, so it needs what that needs.
func (AgentGetQuery) Name() string            { return "MCP get_agent" }
func (AgentGetQuery) Need() access.Scope      { return access.View }
func (AgentGetQuery) Surface() access.Surface { return access.Network }
func (c AgentGetQuery) By() access.Caller     { return c.Caller }

// Action is the audit action of a refused query: the route it reads, as
// the tool wrote it when it read the deck through the API.
func (AgentGetQuery) Action() string { return "GET /v1/state" }
