// Package portfile is the command that takes a firmware file picked for a
// board with no agents deck firmware yet, on a USB port. It works on this
// computer only: the management API is never on the network listener, and
// the bus refuses it from the network all the same.
package portfile

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// PortFileCommand keeps a firmware file for the board on a port after its checks, for PortInstallCommand.
type PortFileCommand struct {
	Port     string        // the port's id
	File     io.Reader     // the file itself, capped by the transport
	Size     int64         // its length as the request says it (-1: unknown)
	FileName string        // its name as picked (X-File-Name)
	Caller   access.Caller // set by the transport
}

func (PortFileCommand) Name() string            { return "POST /admin/v1/ports/{id}/firmware-file" }
func (PortFileCommand) Need() access.Scope      { return access.Admin }
func (PortFileCommand) Surface() access.Surface { return access.Local }
func (c PortFileCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the port as the path has it.
func (c PortFileCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Port, 1) }
