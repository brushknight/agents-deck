// Package mapmove is the command that moves tiles on the agent map, sets
// where it opens, or tidies it up.
package mapmove

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// MapMoveCommand saves Move: the tiles that moved, the zoom and centre, or
// Tidy up. It never touches the links or the agents.
type MapMoveCommand struct {
	Move   agentmap.Move
	Caller access.Caller // set by the transport
}

func (MapMoveCommand) Name() string            { return "PUT /v1/map/positions" }
func (MapMoveCommand) Need() access.Scope      { return access.Act }
func (MapMoveCommand) Surface() access.Surface { return access.Network }
func (c MapMoveCommand) By() access.Caller     { return c.Caller }
