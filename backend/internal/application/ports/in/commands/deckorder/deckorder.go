// Package deckorder is the command that puts the deck in a new order.
package deckorder

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DeckOrderCommand puts the deck in a new order.
type DeckOrderCommand struct {
	IDs    []string      // the agents in their new order
	Caller access.Caller // set by the transport
}

func (DeckOrderCommand) Name() string            { return "POST /v1/order" }
func (DeckOrderCommand) Need() access.Scope      { return access.Act }
func (DeckOrderCommand) Surface() access.Surface { return access.Network }
func (c DeckOrderCommand) By() access.Caller     { return c.Caller }
