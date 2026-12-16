// Package devicechange is the command for an action on a paired board or
// device: approve, scope, rename, revoke or remove it, give a board on USB
// Wi-Fi, or set a board's uplink preference. A Wi-Fi password in its body
// goes over the cable and is never kept, logged or sent back. It works on
// this computer only: the management API is never on the network
// listener, and the bus refuses it from the network all the same.
package devicechange

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// DeviceChangeCommand runs action Do on the device called Device.
type DeviceChangeCommand struct {
	Device string        // the device's id
	Do     string        // approve | scope | rename | revoke | remove | wifi | uplink, as the path has it
	Body   io.Reader     // the action's JSON body; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (DeviceChangeCommand) Name() string            { return "POST /admin/v1/devices/{id}/{action}" }
func (DeviceChangeCommand) Need() access.Scope      { return access.Admin }
func (DeviceChangeCommand) Surface() access.Surface { return access.Local }
func (c DeviceChangeCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the device and the action as the path
// has them.
func (c DeviceChangeCommand) Action() string {
	return strings.NewReplacer("{id}", c.Device, "{action}", c.Do).Replace(c.Name())
}
