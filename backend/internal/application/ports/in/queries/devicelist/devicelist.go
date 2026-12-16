// Package devicelist is the query for the boards page: every paired board
// and device, how it is connected now and its firmware against the latest
// release. It works on this computer only: the management API is never on
// the network listener, and the bus refuses it from the network all the
// same.
package devicelist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DeviceListQuery asks for the boards and devices.
type DeviceListQuery struct {
	Caller access.Caller // set by the transport
}

func (DeviceListQuery) Name() string            { return "GET /admin/v1/devices" }
func (DeviceListQuery) Need() access.Scope      { return access.Admin }
func (DeviceListQuery) Surface() access.Surface { return access.Local }
func (c DeviceListQuery) By() access.Caller     { return c.Caller }
