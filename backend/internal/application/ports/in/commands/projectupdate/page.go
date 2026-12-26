package projectupdate

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ProjectUpdatePageCommand saves a project from the Settings page: the
// whole project, its name too, in place of the one called Project (its
// name or id); the id stays. It works on this computer only.
type ProjectUpdatePageCommand struct {
	Project string        // its name (any case) or id, as the path has it
	Body    io.Reader     // the JSON body; read only once the bus let it through
	Caller  access.Caller // set by the transport
}

func (ProjectUpdatePageCommand) Name() string            { return "POST /admin/v1/projects/{name}/update" }
func (ProjectUpdatePageCommand) Need() access.Scope      { return access.Admin }
func (ProjectUpdatePageCommand) Surface() access.Surface { return access.Local }
func (c ProjectUpdatePageCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the project as the path has it.
func (c ProjectUpdatePageCommand) Action() string {
	return strings.Replace(c.Name(), "{name}", c.Project, 1)
}
