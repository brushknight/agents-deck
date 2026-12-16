package projectcreate

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ProjectCreatePageCommand adds a project from the Settings page (POST
// /admin/v1/projects): its name, folders, tool, account and hat. It works
// on this computer only: the management API is never on the network
// listener, and the bus refuses it from the network all the same.
type ProjectCreatePageCommand struct {
	Body   io.Reader     // the JSON body; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (ProjectCreatePageCommand) Name() string            { return "POST /admin/v1/projects" }
func (ProjectCreatePageCommand) Need() access.Scope      { return access.Admin }
func (ProjectCreatePageCommand) Surface() access.Surface { return access.Local }
func (c ProjectCreatePageCommand) By() access.Caller     { return c.Caller }
