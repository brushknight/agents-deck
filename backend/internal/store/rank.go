package store

import "fmt"

// An agent's rank: 0 to 100, every agent 50 until it is set (agents from
// before ranks included). Equal ranks mean the same level, nothing more:
// get_hierarchy reads links down the ranks, and an agent edits the links and
// ranks of agents ranked below it. The map's lines follow positions.
const (
	MinRank     = 0
	MaxRank     = 100
	DefaultRank = 50
)

// RankOf is e's rank (DefaultRank until it is set).
func (e *Entry) RankOf() int {
	if e.Rank == nil {
		return DefaultRank
	}
	return *e.Rank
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
