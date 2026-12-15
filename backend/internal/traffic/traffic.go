// Package traffic keeps who sent a call to which agent, for the agent map's
// comets. Never the text of anything: an event names two ends and a time.
// It lives in memory only: nothing about traffic is written to disk, and a
// restart starts it empty.
package traffic

import (
	"sort"
	"sync"
	"time"
)

// Unknown is Event.From for an MCP call that didn't say which agent sent it.
const Unknown = "unknown"

// What is kept, all of it bounded.
const (
	PairWindow = 24 * time.Hour // a pair is kept this long after its last event
	HourMax    = 500            // event times kept per pair for its last-hour count
	MaxPairs   = 2000           // pairs kept at once (the one heard from longest ago goes first)
)

// Event is one call from a sender to an agent. It carries no text, ever.
type Event struct {
	From string    // the sending agent's id, a device's name, "web", "local" or "unknown"
	To   string    // the target agent's id
	At   time.Time // when (set by Add when zero)
}

// Pair is the traffic from one sender to one agent: how many in the last
// hour, and the latest.
type Pair struct {
	From    string    `json:"from"`
	To      string    `json:"to"`
	Count1h int       `json:"count1h"`
	Last    time.Time `json:"last"`
}

type pairKey struct{ from, to string }

// Log keeps the traffic of the last PairWindow in memory.
type Log struct {
	mu    sync.Mutex
	pairs map[pairKey][]time.Time // oldest first: the last hour's times, or just the latest
	added func(Event)             // nil: nobody is told
	now   func() time.Time
}

// New starts an empty log on the clock now (serve passes time.Now).
func New(now func() time.Time) *Log {
	return &Log{pairs: map[pairKey][]time.Time{}, now: now}
}

// OnAdd names who is told every event Add records: serve hands the deck's
// notifier (its traffic topic). It never waits: a slow reader misses a
// comet, never blocks a call.
func (l *Log) OnAdd(tell func(Event)) {
	l.mu.Lock()
	l.added = tell
	l.mu.Unlock()
}

// Add records e and tells it (OnAdd).
func (l *Log) Add(e Event) {
	l.mu.Lock()
	if e.At.IsZero() {
		e.At = l.now()
	}
	e.At = e.At.UTC()
	k := pairKey{e.From, e.To}
	ts := append(l.pairs[k], e.At)
	if len(ts) > HourMax {
		ts = ts[len(ts)-HourMax:]
	}
	l.pairs[k] = ts
	l.trim(e.At)
	for len(l.pairs) > MaxPairs {
		l.dropOldest()
	}
	tell := l.added
	l.mu.Unlock()
	if tell != nil {
		tell(e)
	}
}

// trim keeps each pair's times of the last hour (at least its latest) and
// forgets pairs quiet for PairWindow. Called with mu held.
func (l *Log) trim(now time.Time) {
	hour, day := now.Add(-time.Hour), now.Add(-PairWindow)
	for k, ts := range l.pairs {
		if !ts[len(ts)-1].After(day) {
			delete(l.pairs, k)
			continue
		}
		i := min(sort.Search(len(ts), func(i int) bool { return ts[i].After(hour) }), len(ts)-1)
		if i > 0 {
			l.pairs[k] = append([]time.Time(nil), ts[i:]...)
		}
	}
}

// dropOldest forgets the pair heard from longest ago. Called with mu held.
func (l *Log) dropOldest() {
	var old pairKey
	var at time.Time
	first := true
	for k, ts := range l.pairs {
		if last := ts[len(ts)-1]; first || last.Before(at) {
			old, at, first = k, last, false
		}
	}
	delete(l.pairs, old)
}

// Pairs is every pair heard from in the last PairWindow, busiest last hour
// first, then latest first.
func (l *Log) Pairs() []Pair {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.trim(now)
	hour := now.Add(-time.Hour)
	out := make([]Pair, 0, len(l.pairs))
	for k, ts := range l.pairs {
		n := len(ts) - sort.Search(len(ts), func(i int) bool { return ts[i].After(hour) })
		out = append(out, Pair{From: k.from, To: k.to, Count1h: n, Last: ts[len(ts)-1]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count1h != out[j].Count1h {
			return out[i].Count1h > out[j].Count1h
		}
		return out[i].Last.After(out[j].Last)
	})
	return out
}
