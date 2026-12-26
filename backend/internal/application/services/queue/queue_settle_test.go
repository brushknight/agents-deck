package queue

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// settlingTerm is the fake terminal with an agent that has just started:
// Settle waits for it, and records whether the agent's lock was free then.
type settlingTerm struct {
	*terminal
	mu       sync.Mutex
	starting bool
	waits    []bool // per Settle call: the agent's lock was free while it waited
}

func (f *settlingTerm) Settling(string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starting
}

func (f *settlingTerm) Settle(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	free := false
	if unlock, err := f.locks.LockContext(ctx, id); err == nil {
		free = true
		unlock()
	}
	f.mu.Lock()
	f.waits = append(f.waits, free)
	f.mu.Unlock()
}

func (f *settlingTerm) settled() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.waits...)
}

// An agent that has just started may need a few seconds before it takes
// typing. That wait holds no lock: a prompt sent now or in queue mode waits
// before it takes the agent's lock, an interrupt doesn't wait, and the queue
// worker leaves the agent for a later pass rather than wait (one worker
// types for every agent).
func TestPrompt_WaitsForAStartingAgentWithoutTheLock(t *testing.T) {
	d := newDeck(t)
	st := &settlingTerm{terminal: d.term}
	d.p.Prompts, d.p.Typer = st, st
	for _, m := range []prompt.SendMode{prompt.Now, prompt.Type, prompt.Interrupt, prompt.Queue} {
		if _, err := d.send(t, m, string(m)); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		turn(d.st, "a1")
		d.step(time.Second) // the worker sees the turn ran
	}
	if got, want := st.settled(), []bool{true, true, true}; !reflect.DeepEqual(got, want) {
		t.Errorf("waits (lock free in each) %v, want %v: now, type and queue wait without the lock, interrupt doesn't wait", got, want)
	}

	// The worker: a queued prompt for an agent that is still starting stays
	// queued; the next pass after it has settled types it in.
	before := len(d.term.got())
	st.mu.Lock()
	st.starting = true
	st.mu.Unlock()
	turnBusy(d)
	if _, err := d.send(t, prompt.Queue, "later"); err != nil {
		t.Fatal(err)
	}
	idle(d.st, "a1")
	d.step(time.Second)
	if got := d.term.got(); len(got) != before {
		t.Fatalf("typed %q into an agent still starting", got[before:])
	}
	if d.q.Count("a1") != 1 {
		t.Fatalf("queued %d, want 1", d.q.Count("a1"))
	}
	st.mu.Lock()
	st.starting = false
	st.mu.Unlock()
	d.step(time.Second)
	if got := d.term.got(); len(got) != before+1 || got[before] != `a1 "later" false` {
		t.Errorf("after it settled typed %q", got[before:])
	}
}

// turnBusy puts the agent into a turn, so a queue-mode prompt is kept.
func turnBusy(d *deck) {
	d.st.Update("a1", func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
}
