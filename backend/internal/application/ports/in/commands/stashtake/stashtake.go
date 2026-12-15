// Package stashtake is the command that takes agents from the magic trick's giver, or gives them back.
package stashtake

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// StashTakeCommand takes agents from the magic trick's giver, or gives them back.
type StashTakeCommand struct {
	IDs    []string      // the agents taken; empty gives them back
	All    bool          // take the ones the giver shows
	Caller access.Caller // set by the transport
}

func (StashTakeCommand) Name() string            { return "POST /v1/stash" }
func (StashTakeCommand) Need() access.Scope      { return access.Act }
func (StashTakeCommand) Surface() access.Surface { return access.Network }
func (c StashTakeCommand) By() access.Caller     { return c.Caller }
