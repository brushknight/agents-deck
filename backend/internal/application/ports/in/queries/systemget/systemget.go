// Package systemget is the query for the status line the tray app and the
// Settings page show (GET /admin/v1/system, and every 10 seconds on
// /admin/v1/events): the version, the boards, new ports, the update, the
// CPU guard. It works on this computer only.
package systemget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SystemGetQuery asks for the status line's numbers.
type SystemGetQuery struct {
	Caller access.Caller // set by the transport
}

func (SystemGetQuery) Name() string            { return "GET /admin/v1/system" }
func (SystemGetQuery) Need() access.Scope      { return access.Admin }
func (SystemGetQuery) Surface() access.Surface { return access.Local }
func (q SystemGetQuery) By() access.Caller     { return q.Caller }
