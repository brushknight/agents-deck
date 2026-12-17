package deck

import (
	"context"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestSnapshotStuck(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	f := &fakeAgents{entries: []sessions.Entry{
		{A: model.Agent{ID: "w1", Slot: 0, Tool: "claude", Status: model.Running, StatusSince: now.Add(-31 * time.Minute)}},
		{A: model.Agent{ID: "i1", Slot: 1, Status: model.Idle, StatusSince: now.Add(-5 * time.Hour)}},
	}}
	m := New(f)
	m.Now = func() time.Time { return now } // a fake clock
	stuck := func() map[string]bool {
		out := map[string]bool{}
		for _, a := range m.Snapshot().Agents {
			out[a.ID] = a.Stuck
		}
		return out
	}
	if got := stuck(); got["w1"] || got["i1"] {
		t.Errorf("no StuckAfter: %v", got)
	}
	m.StuckAfter = StuckAfterFunc(func() time.Duration { return 30 * time.Minute })
	if got := stuck(); !got["w1"] || got["i1"] {
		t.Errorf("after 31 minutes working: %v", got)
	}
	if ids := m.stuckIDs(); len(ids) != 1 || ids[0] != "w1" {
		t.Errorf("stuck ids: %v", ids)
	}
	m.StuckAfter = StuckAfterFunc(func() time.Duration { return time.Hour })
	if got := stuck(); got["w1"] {
		t.Errorf("an hour's limit: %v", got)
	}
}

func TestStuck(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		status model.Status
		since  time.Duration
		after  time.Duration
		want   bool
	}{
		{model.Running, 31 * time.Minute, 30 * time.Minute, true},
		{model.Waiting, 30 * time.Minute, 30 * time.Minute, true},
		{model.Running, 29 * time.Minute, 30 * time.Minute, false},
		{model.Idle, 5 * time.Hour, 30 * time.Minute, false},
		{model.Error, 5 * time.Hour, 30 * time.Minute, false},
		{model.Running, 5 * time.Hour, 0, false}, // off
	} {
		a := model.Agent{Tool: "claude", Status: c.status, StatusSince: now.Add(-c.since)}
		if got := Stuck(a, now, c.after); got != c.want {
			t.Errorf("%s for %v, after %v: %v", c.status, c.since, c.after, got)
		}
	}
	if Stuck(model.Agent{Tool: "claude", Status: model.Running}, now, time.Minute) {
		t.Error("no status time is never stuck")
	}
}

// Only an agent whose turns the deck sees can be stuck. A Codex agent or a
// shell the deck started in tmux shows "running" from its start until it
// exits, idle or not: never stuck. The same tools in an app (which reports
// their turns), or a Codex thread read from its own logs, can be.
func TestStuckOnlyWhenTheDeckSeesTurns(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		a    model.Agent
		want bool
	}{
		{model.Agent{Tool: "codex"}, false},
		{model.Agent{Tool: "shell"}, false},
		{model.Agent{Tool: "gemini"}, false},
		{model.Agent{Tool: "claude"}, true},
		{model.Agent{Tool: "codex", App: "herdr"}, true},
		{model.Agent{Tool: "codex", External: true}, true},
		{model.Agent{Tool: "claude", External: true}, true},
	} {
		c.a.Status, c.a.StatusSince = model.Running, now.Add(-2*time.Hour)
		if got := Stuck(c.a, now, 5*time.Minute); got != c.want {
			t.Errorf("%s (app %q, external %v) running 2h: stuck %v, want %v", c.a.Tool, c.a.App, c.a.External, got, c.want)
		}
	}
}

// The watch touches the store when an agent turns stuck with time alone,
// and not on a tick that changed nothing.
func TestWatchStuckTouches(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	f := &fakeAgents{entries: []sessions.Entry{{A: model.Agent{ID: "w1", Tool: "claude", Status: model.Running, StatusSince: now.Add(-29 * time.Minute)}}}}
	m := New(f)
	m.StuckAfter = StuckAfterFunc(func() time.Duration { return 30 * time.Minute })
	clock := make(chan time.Time, 1)
	clock <- now
	m.Now = func() time.Time {
		t := <-clock
		clock <- t
		return t
	}
	defer func(e time.Duration) { stuckEvery = e }(stuckEvery)
	stuckEvery = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.WatchStuck(ctx); close(done) }()
	time.Sleep(20 * time.Millisecond)
	if n := f.touches(); n != 0 {
		t.Errorf("touched %d times with nothing new", n)
	}
	<-clock
	clock <- now.Add(2 * time.Minute)
	deadline := time.Now().Add(2 * time.Second)
	for f.touches() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if n := f.touches(); n != 1 {
		t.Errorf("touched %d times, want once", n)
	}
}
