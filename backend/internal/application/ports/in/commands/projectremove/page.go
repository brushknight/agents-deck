package projectremove

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ProjectRemovePageCommand takes a project off the list from the Settings
// page; its folders and agents stay as they are. It works on this computer
// only.
type ProjectRemovePageCommand struct {
	Project string        // its name (any case) or id, as the path has it
	Caller  access.Caller // set by the transport
}

func (ProjectRemovePageCommand) Name() string            { return "POST /admin/v1/projects/{name}/remove" }
func (ProjectRemovePageCommand) Need() access.Scope      { return access.Admin }
func (ProjectRemovePageCommand) Surface() access.Surface { return access.Local }
func (c ProjectRemovePageCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the project as the path has it.
func (c ProjectRemovePageCommand) Action() string {
	return strings.Replace(c.Name(), "{name}", c.Project, 1)
}
