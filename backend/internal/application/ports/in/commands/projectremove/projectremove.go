// Package projectremove is the command that takes a project off the list.
package projectremove

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ProjectRemoveCommand takes a project off the list; its folders and
// agents stay as they are. The MCP tool remove_project sends it, so its
// name is the tool's audit action.
type ProjectRemoveCommand struct {
	Project string        // its name (any case) or id; "" is refused
	Caller  access.Caller // set by the transport
}

func (ProjectRemoveCommand) Name() string            { return "mcp remove_project" }
func (ProjectRemoveCommand) Need() access.Scope      { return access.Admin }
func (ProjectRemoveCommand) Surface() access.Surface { return access.Network }
func (c ProjectRemoveCommand) By() access.Caller     { return c.Caller }
