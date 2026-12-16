// Package updateapply is the command that downloads (if needed) and installs the
// latest release as a job; the service restarts at the end.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package updateapply

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// UpdateApplyCommand installs the latest release.
type UpdateApplyCommand struct {
	Caller access.Caller // set by the transport
}

func (UpdateApplyCommand) Name() string            { return "POST /admin/v1/update/apply" }
func (UpdateApplyCommand) Need() access.Scope      { return access.Admin }
func (UpdateApplyCommand) Surface() access.Surface { return access.Local }
func (c UpdateApplyCommand) By() access.Caller     { return c.Caller }
