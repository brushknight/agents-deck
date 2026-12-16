package store

import (
	"time"
)

// How long each agent worked today: the time it spent running (at work on a
// turn, or its subagents were), since midnight on this computer's clock. It
// comes from the status changes the deck sees anyway (SetStatus), so it
// reads nothing: a stretch of running is added when it ends, and the one
// going on now is added when asked. Kept with the agent, so a restart keeps
// it; agents removed today leave theirs behind, by working folder, until the
// service stops.

func dayOf(t time.Time) string { return t.Format(time.DateOnly) }

// goneWork is the time worked today by agents removed today, by working
// folder.
type goneWork struct {
	day string
	m   map[string]time.Duration
}

func (g *goneWork) add(now time.Time, cwd string, d time.Duration) {
	if day := dayOf(now); g.day != day {
		g.day, g.m = day, map[string]time.Duration{}
	}
	if d > 0 && cwd != "" {
		g.m[cwd] += d
	}
}

// Today is how long each agent on the deck worked today (by id), and how
// long the agents removed today did (by working folder).
func (s *Store) Today(now time.Time) (agents, gone map[string]time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agents = make(map[string]time.Duration, len(s.entries))
	for id, e := range s.entries {
		if d := e.WorkedToday(now); d > 0 {
			agents[id] = d
		}
	}
	gone = map[string]time.Duration{}
	if s.gone.day == dayOf(now) {
		for cwd, d := range s.gone.m {
			gone[cwd] = d
		}
	}
	return agents, gone
}
