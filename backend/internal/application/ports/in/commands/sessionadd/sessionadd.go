// Package sessionadd is the command that puts a Claude session started by hand on the deck.
package sessionadd

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SessionAddCommand puts a Claude session started by hand on the deck.
type SessionAddCommand struct {
	SessionID string        // the Claude session started by hand
	Slot      int           // the deck slot; -1 for the first free one
	Caller    access.Caller // set by the transport
}

func (SessionAddCommand) Name() string            { return "POST /v1/live/{session}/add" }
func (SessionAddCommand) Need() access.Scope      { return access.Admin }
func (SessionAddCommand) Surface() access.Surface { return access.Network }
func (c SessionAddCommand) By() access.Caller     { return c.Caller }
