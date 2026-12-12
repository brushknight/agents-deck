// Package magicview is the command that tells the deck which agents the magic trick's giver shows.
package magicview

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// MagicViewCommand tells the deck which agents the magic trick's giver shows.
type MagicViewCommand struct {
	IDs    []string      // the agents the giver shows now
	Caller access.Caller // set by the transport
}

func (MagicViewCommand) Name() string            { return "POST /v1/magic/view" }
func (MagicViewCommand) Need() access.Scope      { return access.Act }
func (MagicViewCommand) Surface() access.Surface { return access.Network }
func (c MagicViewCommand) By() access.Caller     { return c.Caller }
