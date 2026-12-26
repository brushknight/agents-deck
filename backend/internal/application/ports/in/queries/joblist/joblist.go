// Package joblist is the query for the jobs the service keeps (a flash, a
// board update, an app update, a Bluetooth add), the newest first (GET
// /admin/v1/jobs). It works on this computer only.
package joblist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// JobListQuery asks for every job kept.
type JobListQuery struct {
	Caller access.Caller // set by the transport
}

func (JobListQuery) Name() string            { return "GET /admin/v1/jobs" }
func (JobListQuery) Need() access.Scope      { return access.Admin }
func (JobListQuery) Surface() access.Surface { return access.Local }
func (q JobListQuery) By() access.Caller     { return q.Caller }
