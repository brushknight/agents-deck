// Package deckstate is the query for the deck's state as one caller sees it.
package deckstate

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DeckStateQuery asks for the deck's state as Caller sees it: every agent,
// the limits and the notices, less what the magic trick hides from it.
type DeckStateQuery struct {
	Caller access.Caller // set by the transport
}

func (DeckStateQuery) Name() string            { return "GET /v1/state" }
func (DeckStateQuery) Need() access.Scope      { return access.View }
func (DeckStateQuery) Surface() access.Surface { return access.Network }
func (c DeckStateQuery) By() access.Caller     { return c.Caller }
