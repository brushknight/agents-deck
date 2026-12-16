// Package machinelist is the query that lists the other machines of the
// workspace and how each is now.
package machinelist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// MachineListQuery lists the other machines of the workspace, by name.
type MachineListQuery struct {
	Caller access.Caller // set by the transport
}

func (MachineListQuery) Name() string            { return "GET /v1/machines" }
func (MachineListQuery) Need() access.Scope      { return access.View }
func (MachineListQuery) Surface() access.Surface { return access.Network }
func (c MachineListQuery) By() access.Caller     { return c.Caller }
