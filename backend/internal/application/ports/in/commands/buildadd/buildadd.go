// Package buildadd is the command that adds a firmware build made on this
// computer (agentctl firmware add). It works on this computer only: the
// management API is never on the network listener, and the bus refuses it
// from the network all the same.
package buildadd

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BuildAddCommand checks a build and files it in the firmware-builds folder.
type BuildAddCommand struct {
	Parts       io.Reader     // multipart/form-data: manifest, full and app; capped by the transport
	Size        int64         // its length as the request says it (-1: unknown)
	ContentType string        // the request's Content-Type, with the boundary
	Caller      access.Caller // set by the transport
}

func (BuildAddCommand) Name() string            { return "POST /admin/v1/firmware/builds" }
func (BuildAddCommand) Need() access.Scope      { return access.Admin }
func (BuildAddCommand) Surface() access.Surface { return access.Local }
func (c BuildAddCommand) By() access.Caller     { return c.Caller }
