// Package updateget is the query for the update page: the updater's state, the update
// mode, when the deck last looked and an install that runs.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package updateget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// UpdateGetQuery asks for the update page.
type UpdateGetQuery struct {
	Caller access.Caller // set by the transport
}

func (UpdateGetQuery) Name() string            { return "GET /admin/v1/update" }
func (UpdateGetQuery) Need() access.Scope      { return access.Admin }
func (UpdateGetQuery) Surface() access.Surface { return access.Local }
func (c UpdateGetQuery) By() access.Caller     { return c.Caller }
