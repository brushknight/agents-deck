// Package portflash is the command that installs a release's firmware, or a
// build made on this computer, on the board on a USB port. It works on this
// computer only: the management API is never on the network listener, and
// the bus refuses it from the network all the same.
package portflash

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// PortFlashCommand writes firmware to the board on a USB port, as a job.
type PortFlashCommand struct {
	Port   string        // the port's id (cu.usbmodem1101)
	Body   io.Reader     // {"board", "version", "source"}, read where the checks need it
	Caller access.Caller // set by the transport
}

func (PortFlashCommand) Name() string            { return "POST /admin/v1/ports/{id}/flash" }
func (PortFlashCommand) Need() access.Scope      { return access.Admin }
func (PortFlashCommand) Surface() access.Surface { return access.Local }
func (c PortFlashCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the port as the path has it.
func (c PortFlashCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Port, 1) }
