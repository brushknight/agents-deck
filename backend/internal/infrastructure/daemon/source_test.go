//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// scripted is a sessions.Source that plays what a test gives it: one model
// name per transcript, applied as a harness would report it.
type scripted struct {
	mu    sync.Mutex
	model map[string]string
	reads []string // the transcripts read, in order
}

type scriptedReport struct{ transcript, model string }

func (s *scripted) Read(transcript string, _ sessions.TranscriptTail) sessions.Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, transcript)
	return scriptedReport{transcript, s.model[transcript]}
}

func (r scriptedReport) Apply(e *sessions.Entry) bool {
	if e.Transcript != r.transcript || r.model == "" || e.A.Model == r.model {
		return false
	}
	e.A.Model = r.model
	return true
}

// The tick reads every agent's transcript through the sessions port and
// folds what it reports into that agent, and only that agent.
func TestTickReadsThroughTheSource(t *testing.T) {
	oldLook, oldBin, oldSock := look, tmux.Bin, tmux.Socket
	t.Cleanup(func() { look, tmux.Bin, tmux.Socket = oldLook, oldBin, oldSock })
	tmux.Bin = filepath.Join(t.TempDir(), "no-tmux") // every tmux call fails at once
	tmux.Socket = "agentsdeck-test-none"             // and names no deck's server
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{"a-one": {}, "a-two": {}}}
	}
	src := &scripted{model: map[string]string{"/work/one.jsonl": "claude-test-model"}}
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}, transcripts: src}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-one"), Transcript: "/work/one.jsonl", A: model.Agent{ID: "one", Tool: "shell", Status: model.Idle}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-two"), Transcript: "/work/two.jsonl", A: model.Agent{ID: "two", Tool: "shell", Status: model.Idle}})
	d.tick(1)
	if e, _ := d.Store.Get("one"); e.A.Model != "claude-test-model" {
		t.Errorf("one: model %q", e.A.Model)
	}
	if e, _ := d.Store.Get("two"); e.A.Model != "" {
		t.Errorf("two: model %q", e.A.Model)
	}
	if len(src.reads) != 2 {
		t.Errorf("reads: %v", src.reads)
	}
}

// The Stop hook reads its transcript (the reply, the subagents) before it
// takes the store's lock: a transcript slow to read (a pipe nobody writes
// to yet) holds up the hook, never another agent's Get.
func TestStopHookReadsOutsideTheStore(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "slow.jsonl")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	d.Store.Add(&sessions.Entry{Transcript: fifo, A: model.Agent{ID: "slow", Tool: "claude", Status: model.Running}})
	d.Store.Add(&sessions.Entry{A: model.Agent{ID: "other", Tool: "shell", Status: model.Idle}})

	hooked := make(chan error, 1)
	go func() { hooked <- d.Hook("slow", []byte(`{"hook_event_name": "Stop"}`)) }()
	// Each read of the pipe ends 300 ms after it starts, when a writer comes
	// and goes; meanwhile another agent is read again and again.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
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
		case err := <-hooked:
			if err != nil {
				t.Fatal(err)
			}
			done = true
		default:
			t0 := time.Now()
			d.Store.Get("other")
			worst = max(worst, time.Since(t0))
			time.Sleep(5 * time.Millisecond)
		}
	}
	if worst > 150*time.Millisecond {
		t.Fatalf("Get waited %v for the Stop hook's read", worst)
	}
	if e, _ := d.Store.Get("slow"); e.A.Status != model.Idle {
		t.Errorf("after Stop: %s", e.A.Status)
	}
}
