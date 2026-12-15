// Package linkremove is the command that removes the link between two
// agents.
package linkremove

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// LinkRemoveCommand removes the link between agents A and B (either order).
type LinkRemoveCommand struct {
	A, B   string
	Caller access.Caller // set by the transport
}

func (LinkRemoveCommand) Name() string            { return "DELETE /v1/links/{a}/{b}" }
func (LinkRemoveCommand) Need() access.Scope      { return access.Admin }
func (LinkRemoveCommand) Surface() access.Surface { return access.Network }
func (c LinkRemoveCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with both agents as the path has them. A
// link names two agents and waits for neither: it changes the map, not
// what they do.
func (c LinkRemoveCommand) Action() string {
	return strings.NewReplacer("{a}", c.A, "{b}", c.B).Replace(c.Name())
}
