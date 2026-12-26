package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// drawingTerm is a terminal still drawing its screen until settled.
type drawingTerm struct {
	timedTerm
	settled time.Time
}

func (f *drawingTerm) Capture(terminal.Handle, int) (string, error) {
	if time.Now().Before(f.settled) {
		return fmt.Sprint(time.Now().UnixNano()), nil // a new frame every look
	}
	return "❯", nil
}

// A Claude agent whose session just started (idle: right after you
// trusted its folder) has not always drawn its input box: a prompt typed then
// is lost. The prompt waits until the screen stays still; one typed into an
// agent whose session started a while ago goes in at once.
func TestPromptWaitsForAFreshScreen(t *testing.T) {
	a, b, c := settleStill, settleMax, beforeEnter
	settleStill, settleMax, beforeEnter = 300*time.Millisecond, 3*time.Second, 10*time.Millisecond
	t.Cleanup(func() { settleStill, settleMax, beforeEnter = a, b, c })
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	for _, fresh := range []bool{true, false} {
		start := time.Now()
		f := &drawingTerm{settled: start.Add(500 * time.Millisecond)}
		d := &Daemon{Store: store.New(nil, "test", "0"), term: f}
		id := store.NewID()
		run := start.Add(-time.Hour)
		if fresh {
			run = start
		}
		d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), RunStart: run, A: model.Agent{ID: id, Tool: "claude", Status: model.Idle, Cwd: t.TempDir()}})
		if err := d.Prompt(id, "hi", false); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.events, "|"); got != "paste hi|Enter" {
			t.Fatalf("typed %q", got)
		}
		pasted := f.at[0]
		switch {
		case fresh && pasted.Before(f.settled.Add(settleStill)):
			t.Errorf("pasted %v after the start, before the screen was still for %v (drawn at %v)", pasted.Sub(start), settleStill, f.settled.Sub(start))
		case !fresh && pasted.Sub(start) > 200*time.Millisecond:
			t.Errorf("an agent started an hour ago waited %v", pasted.Sub(start))
		}
	}
}

// The wait for a fresh screen holds no lock (an answer or another prompt to
// the agent isn't kept waiting), and the prompt looks at the agent again
// after it: a hook that put the agent into waiting meanwhile (a question)
// gets the prompt refused as asking, so the queue keeps it, rather than
// typed into the question.
func TestPromptChecksAgainAfterTheWait(t *testing.T) {
	a, b, c := settleStill, settleMax, beforeEnter
	settleStill, settleMax, beforeEnter = 300*time.Millisecond, 3*time.Second, 10*time.Millisecond
	t.Cleanup(func() { settleStill, settleMax, beforeEnter = a, b, c })
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	start := time.Now()
	f := &drawingTerm{settled: start.Add(600 * time.Millisecond)}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: f}
	id := store.NewID()
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), RunStart: start, A: model.Agent{ID: id, Tool: "claude", Status: model.Idle, Cwd: t.TempDir()}})
	if !d.Settling(id) {
		t.Fatal("an agent whose session just started isn't settling")
	}
	done := make(chan error, 1)
	go func() { done <- d.Prompt(id, "hi", false) }()
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	unlock, err := d.agents.LockContext(ctx, id)
	cancel()
	if err != nil {
		t.Fatalf("the agent's lock is held during the wait for its screen: %v", err)
	}
	d.Store.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Asked); return true })
	unlock()
	if err := <-done; !errors.Is(err, apperrors.ErrAgentAsking) {
		t.Fatalf("prompt after the agent turned waiting: %v, want asking", err)
	}
	if len(f.events) != 0 {
		t.Errorf("typed %q into the question", f.events)
	}
	d.Store.Update(id, func(e *sessions.Entry) bool { e.RunStart = start.Add(-time.Hour); return true })
	if d.Settling(id) {
		t.Error("an agent whose session started an hour ago is settling")
	}
}
