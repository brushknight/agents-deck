//go:build !windows

package daemon

import (
	"bytes"
	"errors"
	"log"
	"os"
	"os/exec"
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

// exit14 is the error a plain read-only sqlite3 gives on a WAL database with
// no -wal file: a real one, from a scratch database.
func exit14(t *testing.T) error {
	t.Helper()
	bin := "/usr/bin/sqlite3" // the one the watcher prefers (codex.sqlite3)
	if _, err := os.Stat(bin); err != nil {
		t.Skip("no /usr/bin/sqlite3")
	}
	db := filepath.Join(t.TempDir(), "state_5.sqlite")
	if out, err := exec.Command(bin, db, "pragma journal_mode=wal; create table threads (id text);").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	os.Remove(db + "-wal") // as Codex leaves it closed (macOS's sqlite3 keeps both)
	os.Remove(db + "-shm")
	err := exec.Command(bin, "-readonly", "-json", db, "select id from threads").Run()
	if err == nil || err.Error() != "exit status 14" { // some SQLite builds open it fine
		t.Skipf("this sqlite3 reads it: %v", err)
	}
	return err
}

// A failed read of Codex's thread list (here exit status 14) leaves the
// Codex tiles on the board: it says nothing about the threads.
func TestCodexReadErrorKeepsTheTiles(t *testing.T) {
	src := &scripted{}
	d := &Daemon{Store: store.New(nil, "test", "0"), rollouts: src}
	var r codexReads
	noRollouts := func() ([]codex.Thread, error) { t.Fatal("rollouts read with a good list"); return nil, nil }
	good := []codex.Thread{
		{ID: "thread-one", RolloutPath: "/work/rollout-one.jsonl", Cwd: "/work/app"},
		{ID: "thread-two", RolloutPath: "/work/rollout-two.jsonl", Cwd: "/work/web"},
	}
	step := func(ts []codex.Thread, err error) {
		if ts, ok := r.list(ts, err, noRollouts); ok {
			d.syncCodex(ts)
		}
	}
	step(good, nil)
	step(nil, exit14(t))
	step(nil, exit14(t))
	for _, id := range []string{"thread-one", "thread-two"} {
		if _, ok := d.Store.Get(codex.AgentID(id)); !ok {
			t.Errorf("%s gone after a read error", id)
		}
	}
	// A good read that lists fewer threads still takes the others off.
	step(good[:1], nil)
	if _, ok := d.Store.Get(codex.AgentID("thread-two")); ok {
		t.Error("thread-two kept after a good read without it")
	}
}

// Before any read worked, an error shows the threads from the rollout logs;
// with those unreadable too, the board is left as it is.
func TestCodexReadErrorBeforeAnyGoodRead(t *testing.T) {
	var r codexReads
	fromLogs := []codex.Thread{{ID: "thread-log"}}
	ts, ok := r.list(nil, errors.New("exit status 14"), func() ([]codex.Thread, error) { return fromLogs, nil })
	if !ok || len(ts) != 1 || ts[0].ID != "thread-log" {
		t.Fatalf("got %v %v, want the rollout threads", ts, ok)
	}
	if _, ok := r.list(nil, errors.New("exit status 14"), func() ([]codex.Thread, error) { return nil, os.ErrNotExist }); ok {
		t.Fatal("synced with nothing to go on")
	}
}

// The log names an error when it differs from the last one, and says once
// when reads work again.
func TestCodexReadErrorLogging(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	var r codexReads
	none := func() ([]codex.Thread, error) { return nil, nil }
	for _, err := range []error{
		nil,
		errors.New("exit status 14"), errors.New("exit status 14"),
		errors.New("signal: killed"),
		nil, nil,
		errors.New("exit status 14"),
	} {
		r.list(nil, err, none)
	}
	want := "codex: exit status 14 (keeping the threads already shown)\n" +
		"codex: signal: killed (keeping the threads already shown)\n" +
		"codex: reading Codex's threads again\n" +
		"codex: exit status 14 (keeping the threads already shown)\n"
	if buf.String() != want {
		t.Fatalf("log:\n%s\nwant:\n%s", buf.String(), want)
	}
}
