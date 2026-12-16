// Package mcpget is the query for the MCP section of the Settings page
// (GET /admin/v1/mcp): the tokens, never their secrets, and where MCP
// clients connect. It works on this computer only.
package mcpget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// MCPGetQuery asks for the tokens and where MCP clients connect.
type MCPGetQuery struct {
	Caller access.Caller // set by the transport
}

func (MCPGetQuery) Name() string            { return "GET /admin/v1/mcp" }
func (MCPGetQuery) Need() access.Scope      { return access.Admin }
func (MCPGetQuery) Surface() access.Surface { return access.Local }
func (q MCPGetQuery) By() access.Caller     { return q.Caller }
