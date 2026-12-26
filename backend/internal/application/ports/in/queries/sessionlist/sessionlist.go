// Package sessionlist is the query that lists the Claude sessions started by hand in other terminals.
package sessionlist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SessionListQuery lists the Claude sessions started by hand in other terminals.
type SessionListQuery struct {
	Caller access.Caller // set by the transport
}

func (SessionListQuery) Name() string            { return "GET /v1/live" }
func (SessionListQuery) Need() access.Scope      { return access.Admin }
func (SessionListQuery) Surface() access.Surface { return access.Network }
func (c SessionListQuery) By() access.Caller     { return c.Caller }
