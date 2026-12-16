// Package buildlist is the query for the firmware built on this computer
// (agentctl firmware add). It works on this computer only: the management
// API is never on the network listener, and the bus refuses it from the
// network all the same.
package buildlist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// BuildListQuery asks for the builds made on this computer.
type BuildListQuery struct {
	Caller access.Caller // set by the transport
}

func (BuildListQuery) Name() string            { return "GET /admin/v1/firmware/builds" }
func (BuildListQuery) Need() access.Scope      { return access.Admin }
func (BuildListQuery) Surface() access.Surface { return access.Local }
func (c BuildListQuery) By() access.Caller     { return c.Caller }
