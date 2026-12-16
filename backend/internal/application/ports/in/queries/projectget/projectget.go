// Package projectget is the query for one project, by its name or id, for
// its day on the Settings page (GET /admin/v1/projects/{name}/today). It
// works on this computer only.
package projectget

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ProjectGetQuery asks for the project called Project (its name, any case,
// or its id), with its folders in full.
type ProjectGetQuery struct {
	Project string        // as the path has it
	Caller  access.Caller // set by the transport
}

func (ProjectGetQuery) Name() string            { return "GET /admin/v1/projects/{name}/today" }
func (ProjectGetQuery) Need() access.Scope      { return access.Admin }
func (ProjectGetQuery) Surface() access.Surface { return access.Local }
func (q ProjectGetQuery) By() access.Caller     { return q.Caller }

// Action is its audit action, with the project as the path has it.
func (q ProjectGetQuery) Action() string {
	return strings.Replace(q.Name(), "{name}", q.Project, 1)
}
