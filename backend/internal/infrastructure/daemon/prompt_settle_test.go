package daemon

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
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
