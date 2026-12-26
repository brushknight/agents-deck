package daemon

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// TmuxQuiet counts from the first listing tmux didn't answer, keeps counting
// while it stays silent, and goes back to 0 once it answers.
func TestTmuxQuietCountsFromTheFirstFailure(t *testing.T) {
	d := &Daemon{}
	if q := d.TmuxQuiet(); q != 0 {
		t.Fatalf("before any listing: %s", q)
	}
	failed := tmux.State{Failed: true}
	d.trustLook(failed)
	first := d.tmuxQuiet.Load()
	time.Sleep(5 * time.Millisecond)
	d.trustLook(failed)
	if d.tmuxQuiet.Load() != first {
		t.Fatal("a second failure moved the start of the silence")
	}
	if q := d.TmuxQuiet(); q < 5*time.Millisecond {
		t.Fatalf("after two failures: %s", q)
	}
	d.trustLook(tmux.State{Running: true})
	if q := d.TmuxQuiet(); q != 0 {
		t.Fatalf("after tmux answered: %s", q)
	}
	// tmux saying no server runs is an answer.
	d.trustLook(failed)
	d.trustLook(tmux.State{})
	if q := d.TmuxQuiet(); q != 0 {
		t.Fatalf("after no server: %s", q)
	}
}
