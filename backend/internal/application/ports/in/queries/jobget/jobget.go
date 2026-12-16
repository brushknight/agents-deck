// Package jobget is the query for one job, with its progress (GET
// /admin/v1/jobs/{id}). It works on this computer only.
package jobget

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// JobGetQuery asks for the job with id Job.
type JobGetQuery struct {
	Job    string        // the job's id, as the path has it
	Caller access.Caller // set by the transport
}

func (JobGetQuery) Name() string            { return "GET /admin/v1/jobs/{id}" }
func (JobGetQuery) Need() access.Scope      { return access.Admin }
func (JobGetQuery) Surface() access.Surface { return access.Local }
func (q JobGetQuery) By() access.Caller     { return q.Caller }

// Action is its audit action, with the job as the path has it.
func (q JobGetQuery) Action() string { return strings.Replace(q.Name(), "{id}", q.Job, 1) }
