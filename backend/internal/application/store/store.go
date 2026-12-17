// Package store holds every agent's state, notifies subscribers on change and
// persists the registry so agents survive a daemon restart.
package store

import (
	"crypto/rand"
	"log"
	mrand "math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

type Store struct {
	mu      sync.Mutex
	fileMu  sync.Mutex // serialises writes of the registry file; taken before mu
	saveErr string     // the last save's error ("" when it worked), under fileMu: logged when it changes

	beforeWrite func() // lets a test park a Flush between its snapshot and its write
	entries     map[string]*sessions.Entry
	events      *notifier.Hub              // the deck's notifier: every change is a tick on its deck topic
	repo        repository.AgentRepository // nil: nothing is kept (demo)
	saveReq     chan struct{}
	stop        chan struct{} // closed by Close: the saver ends
	saverDone   chan struct{} // closed when the saver has ended
	closeOnce   sync.Once
	Name        string
	Version     string

	// Telegram is the Telegram bridge's folder (paths.Telegram): a prompt
	// that names files in it is kept with their names only. Set it before
	// Load. "": prompts are kept as they are.
	Telegram string

	// Removed is told the id of an agent that was removed (not one mirrored
	// from another app that went away), after it went: its links go too.
	Removed func(id string)

	// The "Needs you" grid (attention.go): the clock and the random free
	// spot (tests set both), how long an agent stays after it stops needing
	// you, and the timer for the next one to leave.
	now       func() time.Time
	randn     func(n int) int
	linger    time.Duration
	attnTimer *time.Timer

	gone goneWork // time worked today by agents removed today (worked.go)
}

// New is a store that keeps its agents in repo between runs (nil: it keeps
// nothing, as in a demo).
func New(repo repository.AgentRepository, name, version string) *Store {
	s := &Store{entries: map[string]*sessions.Entry{}, events: notifier.New(), repo: repo,
		saveReq: make(chan struct{}, 1), stop: make(chan struct{}), saverDone: make(chan struct{}),
		Name: name, Version: version, now: time.Now, randn: mrand.IntN, linger: AttentionLinger}
	if repo != nil {
		go s.saver()
	} else {
		close(s.saverDone)
	}
	return s
}

// Close ends the delayed saver and waits for a save under way. A change
// not saved yet stays unsaved: call Flush to keep it. Flush still works
// after Close.
func (s *Store) Close() {
	s.closeOnce.Do(func() { close(s.stop) })
	<-s.saverDone
}

// Load restores the kept agents (best effort: a repository that can't
// give them says why itself).
func (s *Store) Load() {
	if s.repo == nil {
		return
	}
	recs, err := s.repo.Load()
	if err != nil {
		return // set aside (filestore logs it)
	}
	s.mu.Lock()
	for _, r := range recs {
		e := fromRecord(r)
		e.A.AttentionSlot = 0 // placed again below, at its old spot (AttnHome) when it still needs you
		if e.A.StatusSince.After(time.Now()) {
			e.A.StatusSince = time.Now().UTC() // saved ahead of the clock (it stepped back since)
		}
		s.scrub(e) // state saved before redaction came in
		s.entries[e.A.ID] = e
	}
	s.arrange()
	s.mu.Unlock()
}

func (s *Store) saver() {
	defer close(s.saverDone)
	for {
		select {
		case <-s.stop:
			return
		case <-s.saveReq:
		}
		t := time.NewTimer(500 * time.Millisecond)
		select {
		case <-s.stop:
			t.Stop()
			return
		case <-t.C:
		}
		s.Flush()
	}
}

// Flush saves the agents now (also called on shutdown so a restart right
// after a change doesn't resurrect removed agents). The save lock is taken
// before the snapshot, so two flushes save in the order they read: an
// older snapshot can't land last. Agents mirrored from other apps aren't
// kept. A failed save is logged, once until it works again.
func (s *Store) Flush() {
	if s.repo == nil {
		return
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	s.mu.Lock()
	recs := make([]agent.Record, 0, len(s.entries))
	for _, e := range s.entries {
		if !e.External {
			recs = append(recs, recordOf(e))
		}
	}
	s.mu.Unlock()
	if s.beforeWrite != nil {
		s.beforeWrite()
	}
	err := s.repo.Save(recs)
	switch {
	case err != nil && s.saveErr == "": // the message names a new temporary file each time
		s.saveErr = err.Error()
		log.Printf("agents.json: not saved: %v", err)
	case err == nil && s.saveErr != "":
		s.saveErr = ""
		log.Printf("agents.json: saved again")
	}
}

// Touch tells every subscriber the state changed (e.g. a hat was picked).
func (s *Store) Touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed()
}

// changed runs after every change, under the lock: the "Needs you" grid is
// worked out again (every source of status passes here), then subscribers
// hear of it and the registry is saved.
func (s *Store) changed() {
	s.arrange()
	s.notify()
}

func (s *Store) notify() {
	notifier.Publish(s.events, notifier.Deck, notifier.Tick{})
	if s.repo != nil {
		select {
		case s.saveReq <- struct{}{}:
		default:
		}
	}
}

// Notifier is the deck's notifier: the store ticks its deck topic after
// every change, and the rest of the deck publishes on it too (serve hands
// it to the server).
func (s *Store) Notifier() *notifier.Hub { return s.events }

// Subscribe returns a channel that receives a tick after every change: the
// deck topic of the store's notifier.
func (s *Store) Subscribe() (<-chan struct{}, func()) {
	return notifier.Subscribe(s.events, notifier.Deck)
}

// Add registers a new agent in the first free slot. Its status starts now.
func (s *Store) Add(e *sessions.Entry) { s.AddSince(e, time.Time{}) }

// AddSince is Add for an agent whose status started at since, by the clock
// of the app that runs it: an agent another app runs, taken on again after
// a restart, keeps the time its status started there. A zero time, or one
// still to come, is now.
func (s *Store) AddSince(e *sessions.Entry, since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	used := map[int]bool{}
	for _, x := range s.entries {
		used[x.A.Slot] = true
	}
	slot := 0
	for used[slot] {
		slot++
	}
	e.A.Slot = slot
	e.A.AttentionSlot, e.Attn.On = 0, false // arrange places it, at AttnHome when the caller kept one
	now := time.Now().UTC()
	e.A.StartedAt, e.A.UpdatedAt = now, now
	e.A.StatusSince = sessions.SinceAt(since)
	s.scrub(e)
	s.entries[e.A.ID] = e
	s.changed()
}

// Reorder puts the listed agents in slots 0..n-1 in that order; agents not
// listed keep their relative order after them. Unknown ids are ignored.
func (s *Store) Reorder(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	listed := map[string]bool{}
	var order []*sessions.Entry
	for _, id := range ids {
		if e, ok := s.entries[id]; ok && !listed[id] {
			listed[id] = true
			order = append(order, e)
		}
	}
	var rest []*sessions.Entry
	for id, e := range s.entries {
		if !listed[id] {
			rest = append(rest, e)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].A.Slot < rest[j].A.Slot })
	order = append(order, rest...)
	changed := false
	for i, e := range order {
		if e.A.Slot != i {
			e.A.Slot = i
			changed = true
		}
	}
	if changed {
		s.changed()
	}
}

// MaxSlot bounds board positions (16 pages of the panel's 16 tiles).
const MaxSlot = 255

// Place puts an agent at any board position. Positions can be left empty, so
// the board can be arranged freely; an agent already there swaps into the
// mover's old position. It reports false for an unknown id or a bad slot.
func (s *Store) Place(id string, slot int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok || slot < 0 || slot > MaxSlot {
		return false
	}
	if e.A.Slot == slot {
		return true
	}
	for _, x := range s.entries {
		if x != e && x.A.Slot == slot {
			x.A.Slot = e.A.Slot
		}
	}
	e.A.Slot = slot
	s.changed()
	return true
}

func (s *Store) Remove(id string) bool {
	s.mu.Lock()
	e, ok := s.entries[id]
	if !ok {
		s.mu.Unlock()
		return false
	}
	now := s.now()
	s.gone.add(now, e.A.Cwd, e.WorkedToday(now))
	delete(s.entries, id)
	s.changed()
	removed := s.Removed
	s.mu.Unlock()
	if removed != nil && !e.External {
		removed(id) // its links go too; never under the lock
	}
	return true
}

// Update mutates one agent under the lock; fn returns false to signal "no change".
func (s *Store) Update(id string, fn func(*sessions.Entry) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		return false
	}
	if fn(e) {
		s.scrub(e)
		e.A.UpdatedAt = time.Now().UTC()
		s.changed()
	}
	return true
}

// Each visits every agent under the lock; fn returns true when it changed something.
func (s *Store) Each(fn func(*sessions.Entry) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dirty := false
	for _, e := range s.entries {
		if fn(e) {
			s.scrub(e)
			e.A.UpdatedAt = time.Now().UTC()
			dirty = true
		}
	}
	if dirty {
		s.changed()
	}
}

// Entries returns copies of every entry, in slot order.
func (s *Store) Entries() []sessions.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]sessions.Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, Copy(e))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].A.Slot < out[j].A.Slot })
	return out
}

// Copy is a copy of e that shares nothing the daemon changes in place under
// the store's lock: its agent (ownCopy) and its question form are its own.
// It has no Usage: that map is the store's bookkeeping of the transcript.
// Call it with the lock held (Each, Update) or on an entry no one else has.
func Copy(e *sessions.Entry) sessions.Entry {
	c := *e
	c.A = ownCopy(c.A)
	c.Usage = nil
	if e.Form != nil {
		f := *e.Form
		f.Questions = slices.Clone(f.Questions)
		for i := range f.Questions {
			f.Questions[i].Options = slices.Clone(f.Questions[i].Options)
		}
		f.Picked = slices.Clone(f.Picked)
		for i := range f.Picked {
			f.Picked[i] = slices.Clone(f.Picked[i])
		}
		f.Answered = slices.Clone(f.Answered)
		c.Form = &f
	}
	return c
}

// ownCopy gives a copy of an agent its own question, options and lists, so
// the daemon changing them under the lock never touches a copy someone reads
// without it.
func ownCopy(a model.Agent) model.Agent {
	if a.Waiting != nil {
		w := *a.Waiting
		w.Options = slices.Clone(w.Options)
		a.Waiting = &w
	}
	if a.Activity != nil {
		act := *a.Activity
		a.Activity = &act
	}
	if a.Error != nil {
		er := *a.Error
		a.Error = &er
	}
	a.Subagents = slices.Clone(a.Subagents)
	return a
}

// Get returns a copy of one entry's wire view and private fields.
func (s *Store) Get(id string) (sessions.Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		return sessions.Entry{}, false
	}
	return Copy(e), true
}

// FindBySession maps a Claude session id to an agent id.
func (s *Store) FindBySession(sid string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.entries {
		if e.SessionID == sid {
			return id
		}
	}
	return ""
}

// Names is the deck's name and version (Name, Version), for the state's
// server part.
func (s *Store) Names() (name, version string) { return s.Name, s.Version }

// NewID returns a short random id ([a-z0-9]{6}).
func NewID() string {
	const al = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = al[int(b[i])%len(al)]
	}
	return string(b)
}

// NewUUID returns a random RFC 4122 v4 uuid.
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	const hx = "0123456789abcdef"
	out := make([]byte, 0, 36)
	for i, c := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hx[c>>4], hx[c&15])
	}
	return string(out)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
