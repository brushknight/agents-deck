//go:build !windows

package daemon

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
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
	d.Store.Add(&store.Entry{Session: store.Tmux("a-one"), Transcript: "/work/one.jsonl", A: model.Agent{ID: "one", Tool: "shell", Status: model.Idle}})
	d.Store.Add(&store.Entry{Session: store.Tmux("a-two"), Transcript: "/work/two.jsonl", A: model.Agent{ID: "two", Tool: "shell", Status: model.Idle}})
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
