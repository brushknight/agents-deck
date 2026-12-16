//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// A transcript that is slow to read (here a pipe nobody writes to yet)
// holds up the tick, never the store: another agent's Get answers at once
// while the tick waits on it.
func TestSlowTranscriptDoesNotHoldTheStore(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "slow.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	oldLook, oldBin, oldSock := look, tmux.Bin, tmux.Socket
	t.Cleanup(func() { look, tmux.Bin, tmux.Socket = oldLook, oldBin, oldSock })
	tmux.Bin = filepath.Join(dir, "no-tmux") // every other tmux call fails at once
	tmux.Socket = "agentsdeck-test-none"     // and names no deck's server
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{"a-slow": {}, "a-other": {}}}
	}
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-slow"), Transcript: fifo, A: model.Agent{ID: "slow", Tool: "shell", Status: model.Idle, StartedAt: long}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-other"), A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle, StartedAt: long}})

	ticked := make(chan struct{})
	go func() { d.tick(1); close(ticked) }()
	// Each read of the pipe ends 300 ms after it starts, when a writer
	// comes and goes; meanwhile another agent is read again and again.
	go func() {
		for {
			select {
			case <-ticked:
				return
			case <-time.After(300 * time.Millisecond):
			}
			if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
		}
	}()
	var worst time.Duration
	for done := false; !done; {
		select {
		case <-ticked:
			done = true
		default:
			t0 := time.Now()
			d.Store.Get("other")
			worst = max(worst, time.Since(t0))
			time.Sleep(5 * time.Millisecond)
		}
	}
	if worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for the tick's read", worst)
	}
}

// slowTmux is a tmux whose capture-pane takes delay; every other command
// fails at once.
func slowTmux(t *testing.T, delay string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tmux")
	script := "#!/bin/sh\ncase \"$*\" in *capture-pane*) sleep " + delay + "; echo made-up screen;; *) exit 1;; esac\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old, oldSock := tmux.Bin, tmux.Socket
	tmux.Bin, tmux.Socket = bin, "agentsdeck-test-none"
	t.Cleanup(func() { tmux.Bin, tmux.Socket = old, oldSock })
}

// worstGet reads agent id again and again until done is closed, and is the
// longest one read took.
func worstGet(d *Daemon, id string, done <-chan struct{}) time.Duration {
	var worst time.Duration
	for {
		select {
		case <-done:
			return worst
		default:
			t0 := time.Now()
			d.Store.Get(id)
			worst = max(worst, time.Since(t0))
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// aged makes agent id an hour old, in its status too (Add sets both to now).
func aged(d *Daemon, id string) {
	long := time.Now().Add(-time.Hour)
	d.Store.Update(id, func(e *sessions.Entry) bool { e.A.StartedAt, e.A.StatusSince = long, long; return true })
}

func idleTick(t *testing.T, sessions ...string) {
	t.Helper()
	old := look
	t.Cleanup(func() { look = old })
	act := map[string]time.Time{}
	for _, s := range sessions {
		act[s] = time.Time{}
	}
	look = func() tmux.State { return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: act} }
}

// A slow screen read for a dialog the hook reported holds up the hook's
// follow-up, never the store.
func TestSlowScreenAfterAHookDoesNotHoldTheStore(t *testing.T) {
	slowTmux(t, "0.4")
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-asks"), A: model.Agent{ID: "asks", Tool: "claude", Status: model.Running}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-other"), A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle}})
	if err := d.Hook("asks", []byte(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"ls"}}`)); err != nil {
		t.Fatal(err)
	}
	if e, _ := d.Store.Get("asks"); e.A.Waiting == nil {
		t.Fatal("no question")
	}
	done := make(chan struct{})
	go func() { d.scans.Wait(); close(done) }()
	if worst := worstGet(d, "other", done); worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for the hook's screen read", worst)
	}
}

// A slow screen read for an agent that is starting (its menus fire no hook)
// is read before the tick takes the store's lock.
func TestSlowScreenInATickDoesNotHoldTheStore(t *testing.T) {
	slowTmux(t, "0.4")
	idleTick(t, "a-starting", "a-other")
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-starting"), A: model.Agent{ID: "starting", Tool: "shell", Status: model.Starting, StartedAt: long}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-other"), A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle, StartedAt: long}})
	aged(d, "starting")
	aged(d, "other")
	done := make(chan struct{})
	go func() { d.tick(1); close(done) }()
	if worst := worstGet(d, "other", done); worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for the tick's screen read", worst)
	}
}

// The turn of a Claude agent that may have ended without its hook is read
// before the tick takes the store's lock: a transcript slow to read (a pipe
// that answers every 300 ms) never holds it.
func TestSlowTurnReadDoesNotHoldTheStore(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "turn.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	slowTmux(t, "0")
	idleTick(t, "a-claude", "a-other")
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	e := &sessions.Entry{Session: sessions.Tmux("a-claude"), Transcript: fifo, A: model.Agent{ID: "claude", Tool: "claude", Status: model.Running, StartedAt: long}}
	d.Store.Add(e)
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-other"), A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle, StartedAt: long}})
	aged(d, "claude")
	aged(d, "other")
	if got, _ := d.Store.Get("claude"); !claude.WouldSettle(got, time.Now()) {
		t.Fatal("the agent would not be settled: the test set-up is off")
	}
	done := make(chan struct{})
	go func() { d.tick(2); close(done) }()
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(300 * time.Millisecond):
			}
			if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
		}
	}()
	if worst := worstGet(d, "other", done); worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for the tick's turn read", worst)
	}
}

// history.json is written after the tick lets go of the store: a slow
// history (here held by the test) holds up the tick, never the store.
func TestHistoryWrittenOutsideTheStoreLock(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	slowTmux(t, "0")
	idleTick(t, "a-other")
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	e := &sessions.Entry{Session: sessions.Tmux("a-gone"), SessionID: sessA, A: model.Agent{ID: "gone", Tool: "claude", Status: model.Exited, Turns: 2, StartedAt: long}}
	d.Store.Add(e)
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-other"), A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle, StartedAt: long}})
	aged(d, "gone")
	aged(d, "other")

	historyMu.Lock() // the history is slow
	done := make(chan struct{})
	go func() { d.tick(1); close(done) }()
	held := make(chan struct{})
	go func() { time.Sleep(400 * time.Millisecond); historyMu.Unlock(); close(held) }()
	worst := worstGet(d, "other", held)
	<-done
	if worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for history.json", worst)
	}
	if _, ok := d.Store.Get("gone"); ok {
		t.Fatal("the exited agent was not removed")
	}
	if len(readHistory()) != 1 {
		t.Fatal("not remembered")
	}
}
