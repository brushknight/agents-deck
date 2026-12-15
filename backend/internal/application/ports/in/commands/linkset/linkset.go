// Package linkset is the command that links two agents: the agent map draws
// a line between them.
package linkset

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// LinkSetCommand links agents A and B (either order).
type LinkSetCommand struct {
	A, B   string
	Caller access.Caller // set by the transport
}

func (LinkSetCommand) Name() string            { return "PUT /v1/links/{a}/{b}" }
func (LinkSetCommand) Need() access.Scope      { return access.Admin }
func (LinkSetCommand) Surface() access.Surface { return access.Network }
func (c LinkSetCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with both agents as the path has them. A
// link names two agents and waits for neither: it changes the map, not
// what they do.
func (c LinkSetCommand) Action() string {
	return strings.NewReplacer("{a}", c.A, "{b}", c.B).Replace(c.Name())
}
