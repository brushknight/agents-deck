// Package boardinstall is the command that installs a firmware file picked
// for a board. It works on this computer only: the management API is never
// on the network listener, and the bus refuses it from the network all the
// same.
package boardinstall

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BoardInstallCommand installs a kept file on its board, as a job.
type BoardInstallCommand struct {
	Device string        // the board's id
	Body   io.Reader     // {"file", "version"}, read where the checks need it
	Caller access.Caller // set by the transport
}

func (BoardInstallCommand) Name() string            { return "POST /admin/v1/devices/{id}/install-file" }
func (BoardInstallCommand) Need() access.Scope      { return access.Admin }
func (BoardInstallCommand) Surface() access.Surface { return access.Local }
func (c BoardInstallCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the device as the path has it.
func (c BoardInstallCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Device, 1) }
