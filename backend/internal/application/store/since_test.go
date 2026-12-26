package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/queue"
)

// A statusSince saved ahead of the clock (the clock stepped back after the
// save) is read back as now, and a turn the deck sees moves it on: a
// prompt typed in before that turn counts as taken, the queue doesn't hold.
func TestFutureSavedStatusSinceDoesNotHoldTheQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "fut0re", Title: "ahead", Tool: "claude", Status: model.Idle}})
	ahead := time.Now().Add(10 * time.Minute).UTC()
	s.Update("fut0re", func(e *sessions.Entry) bool { e.A.StatusSince = ahead; return true })
	s.Flush()

	again := New(fileAt(path), "test", "0")
	again.Load()
	e, _ := again.Get("fut0re")
	if e.A.StatusSince.After(time.Now()) {
		t.Fatalf("loaded statusSince %v is ahead of the clock", e.A.StatusSince)
	}
	typed := e.A.StatusSince
	m := queue.Marks{Sent: true, SentAt: time.Now().Add(-2 * time.Minute), SentSince: typed}
	time.Sleep(2 * time.Millisecond)
	again.Update("fut0re", func(e *sessions.Entry) bool { e.Apply(agent.Working); return true })
	time.Sleep(2 * time.Millisecond)
	again.Update("fut0re", func(e *sessions.Entry) bool { e.Apply(agent.Done); return true })
	e, _ = again.Get("fut0re")
	d := queue.Decide(queue.Agent{OnDeck: true, Status: e.A.Status, Since: e.A.StatusSince, Trusted: true}, m, time.Now(), queue.Timing{TurnWait: time.Minute, Gone: time.Hour})
	if d.Step == queue.NotTaken || !d.Taken {
		t.Fatalf("idle since %v (typed at %v): %+v, want taken", e.A.StatusSince, typed, d)
	}

	// The deck's own change is now even when the stamp is still ahead
	// (an entry not read back through Load).
	x := &sessions.Entry{A: model.Agent{Status: model.Idle, StatusSince: ahead}}
	x.Apply(agent.Working)
	if x.A.StatusSince.After(time.Now()) {
		t.Errorf("a change on the deck kept a stamp ahead of the clock: %v", x.A.StatusSince)
	}
}

// An app's time from before the current stamp (a log read again from its
// start) never takes the stamp back: a queue hold taken at the current
// stamp doesn't lift without a real move.
func TestAppTimeNeverTakesTheStampBack(t *testing.T) {
	now := time.Now().UTC()
	e := &sessions.Entry{A: model.Agent{Status: model.Idle, StatusSince: now}}
	old := now.Add(-time.Hour)
	e.ApplyAt(agent.Working, old)
	e.ApplyAt(agent.Done, old.Add(time.Minute))
	if !e.A.StatusSince.Equal(now) {
		t.Fatalf("old app times moved the stamp to %v, want %v", e.A.StatusSince, now)
	}
	m := queue.Marks{Held: true, HeldSince: now}
	if d := queue.Decide(queue.Agent{OnDeck: true, Status: e.A.Status, Since: e.A.StatusSince, Trusted: true}, m, time.Now(), queue.Timing{TurnWait: time.Minute, Gone: time.Hour}); d.Lift {
		t.Fatal("the hold lifted on a replay of old lines")
	}
}
