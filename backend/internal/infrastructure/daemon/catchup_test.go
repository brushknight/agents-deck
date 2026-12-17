//go:build !windows

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// writeTranscript writes a made-up Claude transcript of about size bytes:
// replies with usage (one output token each) and some text, the last one
// ending its turn. It returns how many replies it wrote.
func writeTranscript(t *testing.T, path string, size int) int {
	t.Helper()
	var b strings.Builder
	text := strings.Repeat("made-up reply text ", 40)
	n := 0
	for b.Len() < size {
		n++
		fmt.Fprintf(&b, `{"type":"user","timestamp":"2026-12-01T10:00:00Z","message":{"content":"step %d"}}`+"\n", n)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":"2026-12-01T10:00:01Z","message":{"id":"m%d","model":"claude-opus-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"%s"}],"usage":{"input_tokens":1,"output_tokens":1}}}`+"\n", n, text)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return n
}

// The first pass after a restart reads every agent's transcript from the
// start. It reads and parses them without the store's lock: reads of the
// store answer at once all the while, and every agent has its numbers after it.
func TestCatchUpDoesNotHoldTheStore(t *testing.T) {
	dir := t.TempDir()
	oldLook, oldBin, oldSock := look, tmux.Bin, tmux.Socket
	t.Cleanup(func() { look, tmux.Bin, tmux.Socket = oldLook, oldBin, oldSock })
	tmux.Bin = filepath.Join(dir, "no-tmux") // every other tmux call fails at once
	tmux.Socket = "agentsdeck-test-none"     // and names no deck's server
	activity := map[string]time.Time{}
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: activity}
	}
	long := time.Now().Add(-time.Hour)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true", reporting: map[string]bool{}}
	want := map[string]int{}
	for i := range 24 {
		id := fmt.Sprintf("cu%04d", i)
		size := 1 << 20
		if i == 0 {
			size = 9 << 20 // more than one chunk
		}
		path := filepath.Join(dir, id+".jsonl")
		want[id] = writeTranscript(t, path, size)
		activity["a-"+id] = time.Time{}
		d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), Transcript: path,
			A: model.Agent{ID: id, Tool: "claude", Status: model.Idle, StartedAt: long}})
	}

	ticked := make(chan time.Duration)
	t0 := time.Now()
	go func() { d.tick(1); ticked <- time.Since(t0) }()
	var worst time.Duration
	reads := 0
	var took time.Duration
	for done := false; !done; {
		select {
		case took = <-ticked:
			done = true
		default:
			r0 := time.Now()
			d.Store.Entries()
			d.Store.Get("cu0001")
			worst = max(worst, time.Since(r0))
			reads++
			time.Sleep(2 * time.Millisecond)
		}
	}
	t.Logf("the first pass took %v; %d store reads, the slowest %v", took, reads, worst)
	bound := 200 * time.Millisecond // without the fix: the whole pass, seconds
	if raceOn {
		bound = 2 * time.Second
	}
	if worst > bound {
		t.Fatalf("a store read waited %v while the first pass read the transcripts", worst)
	}
	for id, n := range want {
		e, _ := d.Store.Get(id)
		if e.A.Tokens.Output != int64(n) || e.A.Model != "claude-opus-5-5" || e.A.LastAnswer == "" {
			t.Errorf("%s: %d output tokens, model %q, answer %d bytes; want %d tokens", id, e.A.Tokens.Output, e.A.Model, len(e.A.LastAnswer), n)
		}
		if e.A.Status != model.Idle {
			t.Errorf("%s: %s after the first pass", id, e.A.Status)
		}
	}
}
