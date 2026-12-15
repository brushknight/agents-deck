// Package hierarchyget is the query for the agents below one agent, as a
// short plain-text tree (the MCP tool get_hierarchy).
package hierarchyget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// HierarchyGetQuery asks for the tree below AgentID; "" is the calling
// agent's, or every tree from its top when the deck can't tell who calls.
type HierarchyGetQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

// Name: it has no route of its own. It reads what GET /v1/state and GET
// /v1/links give the caller, so it needs what they need.
func (HierarchyGetQuery) Name() string            { return "MCP get_hierarchy" }
func (HierarchyGetQuery) Need() access.Scope      { return access.View }
func (HierarchyGetQuery) Surface() access.Surface { return access.Network }
func (c HierarchyGetQuery) By() access.Caller     { return c.Caller }

// Action is the audit action of a refused query: the first route it reads,
// as the tool wrote it when it read the deck through the API.
func (HierarchyGetQuery) Action() string { return "GET /v1/state" }
