// Package projectlist is the query for the project list as the Settings
// page shows it: every project with its folders in full, the tools a
// project can start, and whether this service can start agents. It works
// on this computer only: the management API is never on the network
// listener, and the bus refuses it from the network all the same.
package projectlist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ProjectListQuery asks for the project list.
type ProjectListQuery struct {
	Caller access.Caller // set by the transport
}

func (ProjectListQuery) Name() string            { return "GET /admin/v1/projects" }
func (ProjectListQuery) Need() access.Scope      { return access.Admin }
func (ProjectListQuery) Surface() access.Surface { return access.Local }
func (q ProjectListQuery) By() access.Caller     { return q.Caller }
