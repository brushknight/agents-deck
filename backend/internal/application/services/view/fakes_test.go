package view

import (
	"errors"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// fakeStore keeps the verifier and the attempts in memory.
type fakeStore struct {
	mu       sync.Mutex
	v        *viewpass.Verifier
	broken   bool // the file can't be read
	failSave bool
	tries    map[string]viewpass.Attempts
	all      viewpass.Budget
	marks    viewpass.Marks
	noTries  error // the wrong passwords can't be read
	saves    int   // how often they were saved
}

func (f *fakeStore) Verifier() (viewpass.Verifier, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.broken {
		return viewpass.Verifier{}, false, errors.New("view-password.json: not JSON")
	}
	if f.v == nil {
		return viewpass.Verifier{}, false, nil
	}
	return *f.v, true, nil
}

func (f *fakeStore) SaveVerifier(v viewpass.Verifier) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSave {
		return errors.New("disk full")
	}
	f.v, f.broken = &v, false
	return nil
}

func (f *fakeStore) ClearVerifier() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.v, f.broken = nil, false
	return nil
}

func (f *fakeStore) Attempts() (viewpass.Tries, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noTries != nil {
		return viewpass.Tries{}, f.noTries
	}
	t := viewpass.Tries{Machines: map[string]viewpass.Attempts{}, All: f.all, Marks: f.marks}
	t.All.Recent = append([]time.Time(nil), f.all.Recent...)
	for k, v := range f.tries {
		t.Machines[k] = v
	}
	return t, nil
}

func (f *fakeStore) SaveAttempts(t viewpass.Tries) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves++
	f.tries = map[string]viewpass.Attempts{}
	for k, v := range t.Machines {
		f.tries[k] = v
	}
	f.all, f.marks = t.All, t.Marks
	f.all.Recent = append([]time.Time(nil), t.All.Recent...)
	return nil
}

// fakeAudit keeps the lines.
type fakeAudit struct {
	mu    sync.Mutex
	lines []devices.AuditEntry
}

func (f *fakeAudit) Log(e devices.AuditEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lines = append(f.lines, e)
}

// take gives the lines written since the last take.
func (f *fakeAudit) take() []devices.AuditEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.lines
	f.lines = nil
	return l
}

// fakeClock is a clock a test steps.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
