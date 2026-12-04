// Package traffic records who sent what kind of call to which agent: a
// prompt, an answer, an interrupt, a cancel, a start or a restart. Never the
// text of anything: an event names agents by id, the kind, the transport and
// the time, and nothing else. The agent map draws the live part; the day
// files keep it for statistics later.
package traffic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Kinds of traffic.
const (
	KindPrompt    = "prompt"
	KindAnswer    = "answer"
	KindInterrupt = "interrupt"
	KindCancel    = "cancel"
	KindStart     = "start"
	KindRestart   = "restart"
	KindMessage   = "message" // a message between Claude sessions (read from the receiver's transcript)
)

// Ways a call comes in (Event.Via).
const (
	ViaMCP    = "mcp"    // an MCP client (an agent, when it said which: Event.From)
	ViaWeb    = "web"    // the dashboard
	ViaDevice = "device" // a paired board or phone
	ViaLocal  = "local"  // agentctl or the menu bar app, on the unix socket
	// ViaTranscript: seen in the receiving session's transcript (a message
	// between Claude sessions travels over their own sockets, not the deck).
	ViaTranscript = "transcript"
)

// Unknown is Event.From for an MCP call the deck couldn't match to an agent
// (by its id, its Claude session or its folder: server/caller.go).
const Unknown = "unknown"

// Sizes of what is kept in memory.
const (
	RingSize    = 500            // the last events
	PairWindow  = 24 * time.Hour // per-pair counts reach this far back
	PairMax     = 5000           // event times kept per pair (the oldest go first)
	DefaultDays = 90             // day files kept
	pruneEvery  = 6 * time.Hour
)

// Event is one call aimed at an agent. It carries no text, ever.
type Event struct {
	At      time.Time `json:"at"`
	From    string    `json:"from"` // the sending agent's id, a device's name, "web", "local" or "unknown"
	To      string    `json:"to"`   // the target agent's id
	Kind    string    `json:"kind"`
	Via     string    `json:"via"`
	Machine string    `json:"machine,omitempty"` // the machine it was made on ("" without other machines)
}

// Pair is the traffic of one kind from one sender to one agent: how many in
// the last hour, and the latest.
type Pair struct {
	From    string    `json:"from"`
	To      string    `json:"to"`
	Kind    string    `json:"kind"`
	Count1h int       `json:"count1h"`
	Last    time.Time `json:"last"`
}

type pairKey struct{ from, to, kind string }

// Log keeps the live traffic in memory and appends every event to the day
// file traffic/YYYY-MM-DD.jsonl (UTC dates, mode 0600) under its folder.
type Log struct {
	dir  string // "" = memory only (demo, tests)
	days func() int

	mu    sync.Mutex
	ring  []Event // oldest first, at most RingSize
	pairs map[pairKey][]time.Time
	subs  map[chan Event]bool
	now   func() time.Time
}

// Open starts a log whose day files go in dir ("" = memory only). days says
// how many days of files to keep (nil, or a value under 1: DefaultDays).
func Open(dir string, days func() int) *Log {
	return &Log{dir: dir, days: days, pairs: map[pairKey][]time.Time{}, subs: map[chan Event]bool{}, now: time.Now}
}

// Add records e (its At set now when zero): in memory, in its day file, and
// to every subscriber.
func (l *Log) Add(e Event) {
	l.mu.Lock()
	if e.At.IsZero() {
		e.At = l.now()
	}
	e.At = e.At.UTC()
	l.ring = append(l.ring, e)
	if len(l.ring) > RingSize {
		l.ring = append([]Event(nil), l.ring[len(l.ring)-RingSize:]...)
	}
	k := pairKey{e.From, e.To, e.Kind}
	ts := append(l.pairs[k], e.At)
	if len(ts) > PairMax {
		ts = append([]time.Time(nil), ts[len(ts)-PairMax:]...)
	}
	l.pairs[k] = ts
	l.trim(e.At)
	if l.dir != "" {
		l.write(e)
	}
	subs := make([]chan Event, 0, len(l.subs))
	for c := range l.subs {
		subs = append(subs, c)
	}
	l.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- e:
		default: // a slow reader misses a pulse, never blocks a call
		}
	}
}

// trim drops pair times older than PairWindow. Called with mu held.
func (l *Log) trim(now time.Time) {
	cut := now.Add(-PairWindow)
	for k, ts := range l.pairs {
		i := sort.Search(len(ts), func(i int) bool { return ts[i].After(cut) })
		switch {
		case i == len(ts):
			delete(l.pairs, k)
		case i > 0:
			l.pairs[k] = append([]time.Time(nil), ts[i:]...)
		}
	}
}

// write appends e to its day file. Called with mu held; a failure loses this
// one line, never the call.
func (l *Log) write(e Event) {
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(l.dir, e.At.Format(time.DateOnly)+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, _ = f.Write(append(b, '\n'))
}

// Recent is the last events, oldest first.
func (l *Log) Recent() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Event{}, l.ring...)
}

// Pairs is every pair with traffic in the last PairWindow, busiest last hour
// first, then latest first.
func (l *Log) Pairs() []Pair {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.trim(now)
	hour := now.Add(-time.Hour)
	out := make([]Pair, 0, len(l.pairs))
	for k, ts := range l.pairs {
		i := sort.Search(len(ts), func(i int) bool { return ts[i].After(hour) })
		out = append(out, Pair{From: k.from, To: k.to, Kind: k.kind, Count1h: len(ts) - i, Last: ts[len(ts)-1]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count1h != out[j].Count1h {
			return out[i].Count1h > out[j].Count1h
		}
		return out[i].Last.After(out[j].Last)
	})
	return out
}

// Subscribe returns a channel that gets every event from now on, and the
// function that stops it.
func (l *Log) Subscribe() (<-chan Event, func()) {
	c := make(chan Event, 64)
	l.mu.Lock()
	l.subs[c] = true
	l.mu.Unlock()
	return c, func() {
		l.mu.Lock()
		delete(l.subs, c)
		l.mu.Unlock()
	}
}

// Prune deletes day files older than the days to keep.
func (l *Log) Prune() {
	if l.dir == "" {
		return
	}
	days := DefaultDays
	if l.days != nil && l.days() >= 1 {
		days = l.days()
	}
	l.mu.Lock()
	now := l.now().UTC()
	l.mu.Unlock()
	oldest := now.AddDate(0, 0, -(days - 1)).Format(time.DateOnly) // today counts as one
	names, _ := filepath.Glob(filepath.Join(l.dir, "*.jsonl"))
	for _, p := range names {
		day := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			continue // not a day file: leave it alone
		}
		if day < oldest {
			_ = os.Remove(p)
		}
	}
}

// Run prunes now and every few hours until done is closed.
func (l *Log) Run(done <-chan struct{}) {
	l.Prune()
	t := time.NewTicker(pruneEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			l.Prune()
		}
	}
}
