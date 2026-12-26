// Package tokencreate is the command that makes an MCP token (POST
// /admin/v1/mcp/tokens). The token is a credential: its secret is in the
// answer this once, and never in an audit line or the log. It works on this
// computer only.
package tokencreate

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// TokenCreateCommand makes a token; Body is the request's JSON, {"name",
// "scope"}, which the service reads (at most 4096 bytes).
type TokenCreateCommand struct {
	Body   io.Reader
	Caller access.Caller // set by the transport
}

func (TokenCreateCommand) Name() string            { return "POST /admin/v1/mcp/tokens" }
func (TokenCreateCommand) Need() access.Scope      { return access.Admin }
func (TokenCreateCommand) Surface() access.Surface { return access.Local }
func (c TokenCreateCommand) By() access.Caller     { return c.Caller }
