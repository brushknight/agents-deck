//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/codex"
)

// The Codex watcher reads each thread's rollout log through the sessions
// port and folds what it reports into that thread's agent, and only that one.
func TestCodexReadsThroughTheSource(t *testing.T) {
	src := &scripted{model: map[string]string{"/work/rollout-one.jsonl": "gpt-test"}}
	d := &Daemon{Store: store.New(nil, "test", "0"), rollouts: src}
	d.syncCodex([]codex.Thread{
		{ID: "thread-one", RolloutPath: "/work/rollout-one.jsonl", Cwd: "/work/app"},
		{ID: "thread-two", RolloutPath: "/work/rollout-two.jsonl", Cwd: "/work/web"},
	})
	one, ok := d.Store.Get(codex.AgentID("thread-one"))
	if !ok || one.A.Model != "gpt-test" || one.A.Tool != "codex" || !one.External {
		t.Fatalf("one: %v %+v", ok, one.A)
	}
	if two, _ := d.Store.Get(codex.AgentID("thread-two")); two.A.Model != "" {
		t.Errorf("two: model %q", two.A.Model)
	}
	if len(src.reads) != 2 {
		t.Errorf("reads: %v", src.reads)
	}
}

// rollout writes a rollout log with lines, last written age ago.
func rollout(t *testing.T, age time.Duration, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	var b []byte
	for _, l := range lines {
		b = append(b, l+"\n"...)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	codexStarted  = `{"type":"event_msg","payload":{"type":"task_started"}}`
	codexComplete = `{"type":"event_msg","payload":{"type":"task_complete"}}`
)

// The Codex app closed mid-turn: a rollout that stops at a started turn and
// hasn't been written for over 10 minutes is idle, not working. One written
// to lately is still working.
func TestCodexClosedMidTurnIsIdle(t *testing.T) {
	for _, c := range []struct {
		name string
		age  time.Duration
		want model.Status
	}{
		{"quiet 11 minutes", 11 * time.Minute, model.Idle},
		{"written a minute ago", time.Minute, model.Running},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := rollout(t, c.age, codexStarted)
			d := &Daemon{Store: store.New(nil, "test", "0")}
			d.syncCodex([]codex.Thread{{ID: "thread-one", RolloutPath: path, Cwd: "/work/app"}})
			if e, _ := d.Store.Get(codex.AgentID("thread-one")); e.A.Status != c.want {
				t.Fatalf("status %s, want %s", e.A.Status, c.want)
			}
		})
	}
}

// An idle Codex thread with a quiet rollout is left alone: the rule ends a
// turn, and an idle agent has none, so the next poll changes nothing.
func TestCodexQuietIdleThreadUnchanged(t *testing.T) {
	path := rollout(t, 11*time.Minute, codexStarted, codexComplete)
	d := &Daemon{Store: store.New(nil, "test", "0")}
	threads := []codex.Thread{{ID: "thread-one", RolloutPath: path, Cwd: "/work/app"}}
	d.syncCodex(threads)
	first, _ := d.Store.Get(codex.AgentID("thread-one"))
	if first.A.Status != model.Idle {
		t.Fatalf("status %s", first.A.Status)
	}
	time.Sleep(2 * time.Millisecond)
	d.syncCodex(threads)
	if second, _ := d.Store.Get(codex.AgentID("thread-one")); !second.A.UpdatedAt.Equal(first.A.UpdatedAt) {
		t.Fatalf("an idle thread changed on the next poll: updated %v -> %v", first.A.UpdatedAt, second.A.UpdatedAt)
	}
}
