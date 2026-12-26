// Package portchange is the command for an action on a USB port: register
// it (it's mine), forget it, identify the board on it, borrow it for
// another program on this computer, or return it. It works on this
// computer only: the management API is never on the network listener, and
// the bus refuses it from the network all the same.
package portchange

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// PortChangeCommand runs action Do on the port Port.
type PortChangeCommand struct {
	Port   string        // the port's id (cu.usbmodem1101)
	Do     string        // register | forget | identify | borrow | return, as the path has it
	Body   io.Reader     // {"baud"} or {"seconds"}; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (PortChangeCommand) Name() string            { return "POST /admin/v1/ports/{id}/{action}" }
func (PortChangeCommand) Need() access.Scope      { return access.Admin }
func (PortChangeCommand) Surface() access.Surface { return access.Local }
func (c PortChangeCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the port and the action as the path has
// them.
func (c PortChangeCommand) Action() string {
	return strings.NewReplacer("{id}", c.Port, "{action}", c.Do).Replace(c.Name())
}
