//go:build !windows

package daemon

import (
	"fmt"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/codex"
)

// An agent another app runs is taken on again when the service restarts:
// it keeps the time its status started there. An Orca agent idle for three
// days stays idle for three days, not one minute.
func TestRestartKeepsOrcaStatusSince(t *testing.T) {
	idle := time.Now().Add(-72 * time.Hour).Truncate(time.Millisecond)
	snap := orcaSnap("done", "", "", idle.UnixMilli())
	id := orcaAgentID("tab1:leaf1")
	for run := range 2 { // the service, then the service after a restart
		d := &Daemon{Store: store.New(nil, "test", "0")}
		d.orca.client = &fakeOrca{}
		d.syncOrca(snap)
		d.syncOrca(snap)
		e, _ := d.Store.Get(id)
		if e.A.Status != model.Idle || !e.A.StatusSince.Equal(idle) {
			t.Fatalf("run %d: %s since %v, want idle since %v", run, e.A.Status, e.A.StatusSince, idle)
		}
	}
	// A state that changes while the deck watches starts when Orca says it did.
	d := &Daemon{Store: store.New(nil, "test", "0")}
	d.orca.client = &fakeOrca{}
	d.syncOrca(snap)
	working := time.Now().Add(-5 * time.Second).Truncate(time.Millisecond)
	d.syncOrca(orcaSnap("working", "Bash", "go test ./...", working.UnixMilli()))
	if e, _ := d.Store.Get(id); e.A.Status != model.Running || !e.A.StatusSince.Equal(working) {
		t.Fatalf("%s since %v, want running since %v", e.A.Status, e.A.StatusSince, working)
	}
	// A time still to come (another clock ahead) is now.
	d.syncOrca(orcaSnap("done", "", "", time.Now().Add(time.Hour).UnixMilli()))
	if e, _ := d.Store.Get(id); e.A.Status != model.Idle || time.Since(e.A.StatusSince) > time.Minute || e.A.StatusSince.After(time.Now()) {
		t.Fatalf("%s since %v, want idle since now", e.A.Status, e.A.StatusSince)
	}
}

// A Codex thread is read from the start of its log when the service starts:
// the turns in it are history. Its status starts when the log says, not
// when the deck read it: a thread idle for 15 minutes stays so.
func TestRestartKeepsCodexStatusSince(t *testing.T) {
	started := time.Now().Add(-20 * time.Minute).UTC().Truncate(time.Millisecond)
	done := started.Add(5 * time.Minute)
	path := rollout(t, 15*time.Minute,
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started"}}`, started.Format(time.RFC3339Nano)),
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"made-up answer"}}`, done.Format(time.RFC3339Nano)))
	threads := []codex.Thread{{ID: "thread-one", RolloutPath: path, Cwd: "/work/app", UpdatedAtMs: done.UnixMilli()}}
	for run := range 2 { // the service, then the service after a restart
		d := &Daemon{Store: store.New(nil, "test", "0")}
		d.syncCodex(threads)
		d.syncCodex(threads)
		e, _ := d.Store.Get(codex.AgentID("thread-one"))
		if e.A.Status != model.Idle || !e.A.StatusSince.Equal(done) {
			t.Fatalf("run %d: %s since %v, want idle since %v", run, e.A.Status, e.A.StatusSince, done)
		}
	}
	// Nothing in the log read sets a status (its start was cut off): idle
	// since Codex last wrote to the thread.
	quiet := rollout(t, 15*time.Minute, `{"type":"turn_context","payload":{"model":"gpt-test"}}`)
	d := &Daemon{Store: store.New(nil, "test", "0")}
	d.syncCodex([]codex.Thread{{ID: "thread-two", RolloutPath: quiet, Cwd: "/work/web", UpdatedAtMs: done.UnixMilli()}})
	if e, _ := d.Store.Get(codex.AgentID("thread-two")); e.A.Status != model.Idle || !e.A.StatusSince.Equal(done) {
		t.Fatalf("%s since %v, want idle since %v", e.A.Status, e.A.StatusSince, done)
	}
}
