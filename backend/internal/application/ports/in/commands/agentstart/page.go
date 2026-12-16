package agentstart

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ProjectStartPageCommand starts an agent in a project from Home (POST
// /admin/v1/projects/{name}/start): in its first folder with its tool and
// account, unless the body picks others, and its first prompt once it is
// ready. It works on this computer only.
type ProjectStartPageCommand struct {
	Project string        // its name (any case) or id, as the path has it
	Body    io.Reader     // the JSON body; read only once the bus let it through
	Caller  access.Caller // set by the transport
}

func (ProjectStartPageCommand) Name() string            { return "POST /admin/v1/projects/{name}/start" }
func (ProjectStartPageCommand) Need() access.Scope      { return access.Admin }
func (ProjectStartPageCommand) Surface() access.Surface { return access.Local }
func (c ProjectStartPageCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the project as the path has it.
func (c ProjectStartPageCommand) Action() string {
	return strings.Replace(c.Name(), "{name}", c.Project, 1)
}
