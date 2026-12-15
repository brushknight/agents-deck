package memory

import (
	"slices"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
)

// Agents keeps the deck's agents in memory, for the demo and for tests. It
// keeps what a file would: copies that share nothing with the caller, and
// without the fields the deck works out each time.
type Agents struct {
	mu   sync.Mutex
	kept []agent.Record
}

var _ repository.AgentRepository = (*Agents)(nil)

// Load is a copy of every record kept.
func (m *Agents) Load() ([]agent.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]agent.Record, 0, len(m.kept))
	for _, r := range m.kept {
		out = append(out, keep(r))
	}
	return out, nil
}

// Save replaces what is kept with copies of records.
func (m *Agents) Save(records []agent.Record) error {
	kept := make([]agent.Record, 0, len(records))
	for _, r := range records {
		kept = append(kept, keep(r))
	}
	m.mu.Lock()
	m.kept = kept
	m.mu.Unlock()
	return nil
}

// keep is a copy of r as a file would hold it: its own lists, form and
// pointers, no Stuck or Rank on the agent, and no time the form was typed
// into.
func keep(r agent.Record) agent.Record {
	a := r.Agent
	a.Stuck, a.Rank = false, 0
	if a.Waiting != nil {
		w := *a.Waiting
		w.Options = slices.Clone(w.Options)
		a.Waiting = &w
	}
	a.Activity = clone(a.Activity)
	a.Error = clone(a.Error)
	a.Subagents = slices.Clone(a.Subagents)
	a.Hat = clone(a.Hat)
	a.Account = clone(a.Account)
	a.Project = clone(a.Project)
	a.Pet = clone(a.Pet)
	if a.Pet != nil {
		a.Pet.Hat = clone(a.Pet.Hat)
	}
	r.Agent = a
	r.Rank = clone(r.Rank)
	if r.Form != nil {
		f := *r.Form
		f.Typed = time.Time{}
		f.Questions = slices.Clone(f.Questions)
		for i := range f.Questions {
			f.Questions[i].Options = slices.Clone(f.Questions[i].Options)
		}
		f.Picked = slices.Clone(f.Picked)
		for i := range f.Picked {
			f.Picked[i] = slices.Clone(f.Picked[i])
		}
		f.Answered = slices.Clone(f.Answered)
		r.Form = &f
	}
	return r
}

// clone is a copy of what p points to, or nil.
func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}
