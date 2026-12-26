// Package projectcreate is the command that adds a project.
package projectcreate

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ProjectCreateCommand adds a project. The MCP tool create_project sends
// it, so its name is the tool's audit action.
type ProjectCreateCommand struct {
	Project string // its name; "" is refused
	Folders []string
	Tool    string        // what its agents start with; "" is claude
	Account string        // the Claude account they start in; "" is the default
	Caller  access.Caller // set by the transport
}

func (ProjectCreateCommand) Name() string            { return "mcp create_project" }
func (ProjectCreateCommand) Need() access.Scope      { return access.Admin }
func (ProjectCreateCommand) Surface() access.Surface { return access.Network }
func (c ProjectCreateCommand) By() access.Caller     { return c.Caller }
