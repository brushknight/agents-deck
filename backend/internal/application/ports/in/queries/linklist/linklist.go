// Package linklist is the query for the links between agents.
package linklist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// LinkListQuery asks for every link between agents.
type LinkListQuery struct {
	Caller access.Caller // set by the transport
}

func (LinkListQuery) Name() string            { return "GET /v1/links" }
func (LinkListQuery) Need() access.Scope      { return access.View }
func (LinkListQuery) Surface() access.Surface { return access.Network }
func (c LinkListQuery) By() access.Caller     { return c.Caller }
