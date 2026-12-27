// Package throttle holds the two small rate rules the deck repeats: "at
// most once every so long, per key" (Every) and a wait that doubles between
// a floor and a ceiling (Double). The caller passes the time, so a test can
// set it.
package throttle

import "time"

// Every says yes to a key at most once per Period. Max caps the keys kept
// (0: no cap): when it is reached, every key is forgotten before the next
// one is noted, so a stream of new keys can't grow it without end. The zero
// Every with a Period set is ready; it isn't safe for concurrent use (the
// caller holds its own lock).
type Every struct {
	Period time.Duration
	Max    int
	last   map[string]note
}

type note struct {
	at      time.Time
	skipped int
}

// Allow says whether key may go now, and notes it when it may. A time
// before the one noted (a clock set back) lets it go.
func (e *Every) Allow(key string, now time.Time) bool {
	ok, _ := e.AllowCount(key, now)
	return ok
}

// AllowCount is Allow that also says how many times key was turned down
// since it last went (0 when it is turned down now).
func (e *Every) AllowCount(key string, now time.Time) (ok bool, skipped int) {
	n, seen := e.last[key]
	if seen {
		if d := now.Sub(n.at); d >= 0 && d < e.Period {
			n.skipped++
			e.last[key] = n
			return false, 0
		}
	}
	if e.last == nil {
		e.last = map[string]note{}
	}
	if e.Max > 0 && len(e.last) >= e.Max {
		clear(e.last)
	}
	e.last[key] = note{at: now}
	return true, n.skipped
}

// Double is the next wait after wait: twice it, at least lo and at most hi.
func Double(wait, lo, hi time.Duration) time.Duration {
	return min(max(2*wait, lo), hi)
}
