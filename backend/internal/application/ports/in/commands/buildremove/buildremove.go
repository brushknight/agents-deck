// Package buildremove is the command that removes firmware builds made on
// this computer. It works on this computer only: the management API is never
// on the network listener, and the bus refuses it from the network all the
// same.
package buildremove

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BuildRemoveCommand removes a board's build of a version, or all of them.
type BuildRemoveCommand struct {
	Board   string        // the board's folder name
	Version string        // one version, or "all"
	Caller  access.Caller // set by the transport
}

func (BuildRemoveCommand) Name() string            { return "DELETE /admin/v1/firmware/builds/{board}/{version}" }
func (BuildRemoveCommand) Need() access.Scope      { return access.Admin }
func (BuildRemoveCommand) Surface() access.Surface { return access.Local }
func (c BuildRemoveCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the board and version as the path has them.
func (c BuildRemoveCommand) Action() string {
	return strings.NewReplacer("{board}", c.Board, "{version}", c.Version).Replace(c.Name())
}
