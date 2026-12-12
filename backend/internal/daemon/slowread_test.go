//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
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
	oldLook, oldBin := look, tmux.Bin
	t.Cleanup(func() { look, tmux.Bin = oldLook, oldBin })
	tmux.Bin = filepath.Join(dir, "no-tmux") // every other tmux call fails at once
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{"a-slow": {}, "a-other": {}}}
	}
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New("", "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	d.Store.Add(&store.Entry{TmuxName: "a-slow", Transcript: fifo, A: model.Agent{ID: "slow", Tool: "shell", Status: model.Idle, StartedAt: long}})
	d.Store.Add(&store.Entry{TmuxName: "a-other", A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle, StartedAt: long}})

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
