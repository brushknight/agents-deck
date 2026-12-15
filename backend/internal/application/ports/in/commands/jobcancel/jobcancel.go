// Package jobcancel is the command that stops a running job (a flash, a
// board update, an install). It works on this computer only: the management
// API is never on the network listener, and the bus refuses it from the
// network all the same.
package jobcancel

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"strings"
)

// JobCancelCommand stops a running job.
type JobCancelCommand struct {
	Job    string        // the job's id
	Caller access.Caller // set by the transport
}

func (JobCancelCommand) Name() string            { return "POST /admin/v1/jobs/{id}/cancel" }
func (JobCancelCommand) Need() access.Scope      { return access.Admin }
func (JobCancelCommand) Surface() access.Surface { return access.Local }
func (c JobCancelCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the job as the path has it.
func (c JobCancelCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.Job, 1) }
