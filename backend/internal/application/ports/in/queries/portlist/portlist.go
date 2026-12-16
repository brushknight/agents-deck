// Package portlist is the query for the USB ports page: every serial port
// this computer lists that may be a board, and every registered one, with
// its state and the board on it. It works on this computer only: the
// management API is never on the network listener, and the bus refuses it
// from the network all the same.
package portlist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// PortListQuery asks for the USB ports.
type PortListQuery struct {
	Caller access.Caller // set by the transport
}

func (PortListQuery) Name() string            { return "GET /admin/v1/ports" }
func (PortListQuery) Need() access.Scope      { return access.Admin }
func (PortListQuery) Surface() access.Surface { return access.Local }
func (c PortListQuery) By() access.Caller     { return c.Caller }
