// Package eventswatch is the query behind the management API's own event
// stream (GET /admin/v1/events): it follows every change to every job
// until the stream ends. The stream is not /v1/events, which also goes to
// paired devices on the network and over Deck Link. It works on this
// computer only.
package eventswatch

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// EventsWatchQuery asks to follow the jobs.
type EventsWatchQuery struct {
	Caller access.Caller // set by the transport
}

func (EventsWatchQuery) Name() string            { return "GET /admin/v1/events" }
func (EventsWatchQuery) Need() access.Scope      { return access.Admin }
func (EventsWatchQuery) Surface() access.Surface { return access.Local }
func (q EventsWatchQuery) By() access.Caller     { return q.Caller }
