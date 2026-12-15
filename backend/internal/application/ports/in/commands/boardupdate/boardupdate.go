// Package boardupdate is the command that updates a board's firmware: over
// its USB cable, or over Wi-Fi. It works on this computer only: the
// management API is never on the network listener, and the bus refuses it
// from the network all the same.
package boardupdate

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BoardUpdateCommand updates a board to a release, or to a build made on this computer, as a job.
type BoardUpdateCommand struct {
	Device string        // the board's id
	Body   io.Reader     // {"version", "source"}, read where the checks need it
	Caller access.Caller // set by the transport
}

func (BoardUpdateCommand) Name() string            { return "POST /admin/v1/devices/{id}/update" }
func (BoardUpdateCommand) Need() access.Scope      { return access.Admin }
func (BoardUpdateCommand) Surface() access.Surface { return access.Local }
func (c BoardUpdateCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the device as the path has it.
func (c BoardUpdateCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Device, 1) }
