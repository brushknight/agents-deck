// Package projectupdate is the command that renames a project, changes its folders, or its tool or account.
package projectupdate

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ProjectUpdateCommand changes a project; nil and empty leave a part as it
// is. The MCP tool update_project sends it, so its name is the tool's audit
// action.
type ProjectUpdateCommand struct {
	Project                   string  // its name (any case) or id; "" is refused
	NewName                   *string // "" is refused: leave it out to keep the name
	Tool, Account             *string
	AddFolders, RemoveFolders []string
	Caller                    access.Caller // set by the transport
}

func (ProjectUpdateCommand) Name() string            { return "mcp update_project" }
func (ProjectUpdateCommand) Need() access.Scope      { return access.Admin }
func (ProjectUpdateCommand) Surface() access.Surface { return access.Network }
func (c ProjectUpdateCommand) By() access.Caller     { return c.Caller }
