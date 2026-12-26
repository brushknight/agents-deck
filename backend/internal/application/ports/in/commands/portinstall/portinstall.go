// Package portinstall is the command that writes a firmware file picked for
// the board on a USB port. It works on this computer only: the management
// API is never on the network listener, and the bus refuses it from the
// network all the same.
package portinstall

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// PortInstallCommand writes a kept file at 0x0 on the board on a port, as a job.
type PortInstallCommand struct {
	Port   string        // the port's id
	Body   io.Reader     // {"file"}, read where the checks need it
	Caller access.Caller // set by the transport
}

func (PortInstallCommand) Name() string            { return "POST /admin/v1/ports/{id}/install-file" }
func (PortInstallCommand) Need() access.Scope      { return access.Admin }
func (PortInstallCommand) Surface() access.Surface { return access.Local }
func (c PortInstallCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the port as the path has it.
func (c PortInstallCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Port, 1) }
