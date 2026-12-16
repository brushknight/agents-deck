package daemon

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// timedTerm is a terminal that notes what the deck typed and when.
type timedTerm struct {
	mu     sync.Mutex
	events []string
	at     []time.Time
}

func (f *timedTerm) note(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events, f.at = append(f.events, s), append(f.at, time.Now())
}

func (f *timedTerm) Paste(_ terminal.Handle, text string) error { f.note("paste " + text); return nil }
func (f *timedTerm) Send(_ terminal.Handle, text string, keys ...terminal.Key) error {
	for _, k := range keys {
		f.note(text + string(k))
	}
	return nil
}
func (f *timedTerm) Capture(terminal.Handle, int) (string, error) { return "", nil }
func (f *timedTerm) Kill(terminal.Handle) error                   { return nil }
func (f *timedTerm) List() ([]terminal.Handle, error)             { return nil, nil }

// A prompt is pasted, then Enter comes at least beforeEnter later, so the
// agent has taken the whole paste first. With an interrupt, Escape comes
// first, and the paste at least afterInterrupt later.
func TestPromptWaits(t *testing.T) {
	a, b := afterInterrupt, beforeEnter
	afterInterrupt, beforeEnter = 300*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { afterInterrupt, beforeEnter = a, b })
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	for _, c := range []struct {
		status    model.Status
		interrupt bool
		want      string
		waits     []time.Duration
	}{
		{model.Idle, false, "paste hi|Enter", []time.Duration{beforeEnter}},
		{model.Running, true, "Escape|paste hi|Enter", []time.Duration{afterInterrupt, beforeEnter}},
	} {
		f := &timedTerm{}
		d := &Daemon{Store: store.New(nil, "test", "0"), term: f}
		id := store.NewID()
		d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Tool: "claude", Status: c.status, Cwd: t.TempDir()}})
		if err := d.Prompt(id, "hi", c.interrupt); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.events, "|"); got != c.want {
			t.Fatalf("typed %q, want %q", got, c.want)
		}
		for i, w := range c.waits {
			if gap := f.at[i+1].Sub(f.at[i]); gap < w {
				t.Errorf("%s: %q came %v after %q, want at least %v", c.want, f.events[i+1], gap, f.events[i], w)
			}
		}
	}
}
