// Package hatlist is the query that lists the hat shapes and colors, and the hats set by folder.
package hatlist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// HatListQuery lists the hat shapes and colors, and the hats set by folder.
type HatListQuery struct {
	Caller access.Caller // set by the transport
}

func (HatListQuery) Name() string            { return "GET /v1/hats" }
func (HatListQuery) Need() access.Scope      { return access.View }
func (HatListQuery) Surface() access.Surface { return access.Network }
func (c HatListQuery) By() access.Caller     { return c.Caller }
