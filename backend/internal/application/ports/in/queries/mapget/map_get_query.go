// Package mapget is the query for the agent map as one caller sees it.
package mapget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// MapGetQuery asks for the agent map of the agents Caller sees: each tile's
// spot, a line per link between two of them, and the traffic. It never
// changes anything.
type MapGetQuery struct {
	Caller access.Caller // set by the transport
}

func (MapGetQuery) Name() string            { return "GET /v1/map" }
func (MapGetQuery) Need() access.Scope      { return access.View }
func (MapGetQuery) Surface() access.Surface { return access.Network }
func (c MapGetQuery) By() access.Caller     { return c.Caller }
