package store

import (
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

// An agent's rank: see sessions.DefaultRank.
const (
	MinRank     = sessions.MinRank
	MaxRank     = sessions.MaxRank
	DefaultRank = sessions.DefaultRank
)

// CheckRank: a rank is MinRank to MaxRank. The transports check a rank
// change's body with it before they send the command.
func CheckRank(n int) error {
	if n < MinRank || n > MaxRank {
		return fmt.Errorf("a rank is %d to %d", MinRank, MaxRank)
	}
	return nil
}

// Rank is the rank of agent id, and whether there is one.
func (s *Store) Rank(id string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		return 0, false
	}
	return e.RankOf(), true
}

// SetRank sets agent id's rank (MinRank to MaxRank) and keeps it on its
// record. It stays while the agent is stopped, and goes when it is removed.
func (s *Store) SetRank(id string, rank int) error {
	if rank < MinRank || rank > MaxRank {
		return fmt.Errorf("a rank is %d to %d", MinRank, MaxRank)
	}
	if !s.Update(id, func(e *Entry) bool {
		if e.RankOf() == rank && e.Rank != nil {
			return false
		}
		e.Rank = &rank
		return true
	}) {
		if _, ok := s.Get(id); !ok {
			return ErrNoAgent
		}
	}
	return nil
}

// SetProject sets agent id's project and keeps it on its record: nil goes
// back to the project of its folder, "" is no project, else the project with
// that id (the caller checks it exists).
func (s *Store) SetProject(id string, projectID *string) error {
	if !s.Update(id, func(e *Entry) bool {
		set, pid := projectID != nil, ""
		if set {
			pid = *projectID
		}
		if e.ProjectSet == set && e.ProjectID == pid {
			return false
		}
		e.ProjectSet, e.ProjectID = set, pid
		return true
	}) {
		if _, ok := s.Get(id); !ok {
			return ErrNoAgent
		}
	}
	return nil
}
