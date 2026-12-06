package store

import (
	"context"
	"slices"
	"time"
)

// StuckEvery is how often WatchStuck looks for agents that became stuck (or
// stopped being stuck) with no other change.
const StuckEvery = 30 * time.Second

// WatchStuck tells every screen when the set of stuck agents changes. An
// agent turns stuck by time passing, with no event of its own, so something
// has to look. It runs until ctx ends.
func (s *Store) WatchStuck(ctx context.Context) {
	t := time.NewTicker(StuckEvery)
	defer t.Stop()
	last := s.stuckIDs()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if now := s.stuckIDs(); !slices.Equal(now, last) {
				last = now
				s.Touch()
			}
		}
	}
}

// stuckIDs is the ids of this machine's stuck agents, in slot order.
func (s *Store) stuckIDs() []string {
	var ids []string
	for _, a := range s.LocalSnapshot().Agents {
		if a.Stuck {
			ids = append(ids, a.ID)
		}
	}
	return ids
}
