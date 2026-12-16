// Package updatecheck is the command that looks for a new release of agents deck
// now; one that is out is then downloaded and checked, so it is ready to
// install.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package updatecheck

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// UpdateCheckCommand looks for a new release.
type UpdateCheckCommand struct {
	Caller access.Caller // set by the transport
}

func (UpdateCheckCommand) Name() string            { return "POST /admin/v1/update/check" }
func (UpdateCheckCommand) Need() access.Scope      { return access.Admin }
func (UpdateCheckCommand) Surface() access.Surface { return access.Local }
func (c UpdateCheckCommand) By() access.Caller     { return c.Caller }
