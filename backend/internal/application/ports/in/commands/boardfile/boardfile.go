// Package boardfile is the command that takes a firmware file picked on this
// computer for a board. It works on this computer only: the management API
// is never on the network listener, and the bus refuses it from the network
// all the same.
package boardfile

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BoardFileCommand keeps a firmware file for a board after its checks, for BoardInstallCommand.
type BoardFileCommand struct {
	Device   string        // the board's id
	File     io.Reader     // the file itself, capped by the transport
	Size     int64         // its length as the request says it (-1: unknown)
	FileName string        // its name as picked (X-File-Name)
	Caller   access.Caller // set by the transport
}

func (BoardFileCommand) Name() string            { return "POST /admin/v1/devices/{id}/firmware-file" }
func (BoardFileCommand) Need() access.Scope      { return access.Admin }
func (BoardFileCommand) Surface() access.Surface { return access.Local }
func (c BoardFileCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the device as the path has it.
func (c BoardFileCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Device, 1) }
