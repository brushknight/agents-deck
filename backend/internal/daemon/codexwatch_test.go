//go:build !windows

package daemon

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/codex"
	"github.com/brushknight/agents-deck/backend/internal/store"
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
