// Package tokenchange is the command that revokes an MCP token (it stops
// working at once and stays listed) or removes it (POST
// /admin/v1/mcp/tokens/{name}/{action}). It works on this computer only.
package tokenchange

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// TokenChangeCommand revokes or removes the token called Token.
type TokenChangeCommand struct {
	Token  string        // the token's name, never its secret
	Do     string        // "revoke" or "remove", as the path has it
	Caller access.Caller // set by the transport
}

func (TokenChangeCommand) Name() string            { return "POST /admin/v1/mcp/tokens/{name}/{action}" }
func (TokenChangeCommand) Need() access.Scope      { return access.Admin }
func (TokenChangeCommand) Surface() access.Surface { return access.Local }
func (c TokenChangeCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the token's name and the action as the
// path has them.
func (c TokenChangeCommand) Action() string {
	return strings.NewReplacer("{name}", c.Token, "{action}", c.Do).Replace(c.Name())
}
