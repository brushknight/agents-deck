package firmware

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/eventswatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/jobget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/joblist"
)

// The jobs as the management API reads them: the list, one job, and the
// stream of their changes. Each needs admin and is marked Local.

// RegisterJobs puts the job queries on b.
func RegisterJobs(b *bus.Bus, s *Service) {
	bus.Register(b, s.JobList)
	bus.Register(b, s.JobGet)
	bus.Register(b, s.Watch)
}

// JobList is every job kept, the newest first.
type JobList struct {
	Jobs []Job `json:"jobs"`
}

// JobList lists the jobs.
func (s *Service) JobList(_ context.Context, _ joblist.JobListQuery) (JobList, error) {
	return JobList{Jobs: s.jobs.List()}, nil
}

// JobGet is one job, while it is kept.
func (s *Service) JobGet(_ context.Context, q jobget.JobGetQuery) (Job, error) {
	j, ok := s.jobs.Get(q.Job)
	if !ok {
		return Job{}, apperrors.Refuse(404, "no such job (jobs are kept until the service restarts)")
	}
	return j, nil
}

// Watching follows every change to every job: each one comes on Jobs
// until Stop is called.
type Watching struct {
	Jobs <-chan Job
	Stop func()
}

// Watch starts following the jobs.
func (s *Service) Watch(_ context.Context, _ eventswatch.EventsWatchQuery) (Watching, error) {
	ch, stop := s.jobs.Subscribe()
	return Watching{Jobs: ch, Stop: stop}, nil
}
