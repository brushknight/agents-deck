package store

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// An agents.json cut short is set aside, not read as no agents, so the
// first save after a restart can't wipe the agents in it.
func TestLoadSetsATruncatedFileAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "one", Tool: "claude"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "a2", Title: "two", Tool: "claude"}})
	s.Flush()
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, full[:len(full)/2], 0o600); err != nil {
		t.Fatal(err)
	}

	again := New(fileAt(path), "test", "0")
	again.Load()
	if n := len(snapshotOf(again).Agents); n != 0 {
		t.Errorf("read %d agents from a broken file", n)
	}
	again.Flush()
	es, _ := os.ReadDir(dir)
	var aside string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "agents.json.bad-") {
			aside = e.Name()
		}
	}
	if aside == "" {
		t.Fatalf("nothing set aside: %v", es)
	}
	b, _ := os.ReadFile(filepath.Join(dir, aside))
	if string(b) != string(full[:len(full)/2]) {
		t.Errorf("%s holds %q", aside, b)
	}
}

// Flushes that run at once write in the order they read: once they are all
// done, the file has the last change, never an older snapshot.
func TestFlushNeverWritesAnOlderSnapshotLast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "0", Tool: "claude"}})
	for range 10 {
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.Update("a1", func(e *sessions.Entry) bool { e.A.Title = strconv.Itoa(i); return true })
				s.Flush()
			}()
		}
		wg.Wait()
		want, _ := s.Get("a1")
		again := New(fileAt(path), "test", "0")
		again.Load()
		if got, _ := again.Get("a1"); got.A.Title != want.A.Title {
			t.Fatalf("file has %q, the store %q", got.A.Title, want.A.Title)
		}
	}
}

// A Flush parked between its snapshot and its write holds back a later one,
// which then writes the newer state last.
func TestFlushWritesInTheOrderItRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	parked, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	s.beforeWrite = func() { // parks the first flush only; a later one passes
		if first.CompareAndSwap(false, true) {
			close(parked)
			<-release
		}
	}
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "old", Tool: "claude"}})
	done := make(chan struct{})
	go func() { s.Flush(); close(done) }()
	<-parked // the first flush has "old" and waits to write it
	s.Update("a1", func(e *sessions.Entry) bool { e.A.Title = "new"; return true })
	second := make(chan struct{})
	go func() { s.Flush(); close(second) }()
	time.Sleep(50 * time.Millisecond) // the second flush would write "new" now, if it could
	close(release)
	<-done
	<-second
	again := New(fileAt(path), "test", "0")
	again.Load()
	if got, _ := again.Get("a1"); got.A.Title != "new" {
		t.Fatalf("file has %q, want the newer state", got.A.Title)
	}
}

// A save marshals its own copy of each agent, outside the lock: a change
// made while it waits to write (the question, an option, a subagent) is not
// in that write, and is in the next. Run with -race.
func TestFlushWritesTheCopyItTook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Close() // no delayed save: only the two flushes below write
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "old", Tool: "claude", Status: model.Waiting,
		Waiting:   &model.Prompt{ID: "p1", Kind: "question", Title: "old question", Options: []model.Option{{Key: "1", Label: "yes"}}},
		Subagents: []model.Subagent{{ID: "sa1", Title: "old subagent"}}}})
	parked, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	s.beforeWrite = func() { // parks the first flush only; a later one passes
		if first.CompareAndSwap(false, true) {
			close(parked)
			<-release
		}
	}
	done := make(chan struct{})
	go func() { s.Flush(); close(done) }()
	<-parked // the first flush has its copy and waits to write it
	s.Update("a1", func(e *sessions.Entry) bool {
		e.A.Waiting.Title = "new question"
		e.A.Waiting.Options[0].Label = "no"
		e.A.Subagents[0].Title = "new subagent"
		return true
	})
	close(release)
	<-done
	read := func() (string, string, string) {
		t.Helper()
		again := New(fileAt(path), "test", "0")
		again.Load()
		g, ok := again.Get("a1")
		if !ok || g.A.Waiting == nil || len(g.A.Waiting.Options) != 1 || len(g.A.Subagents) != 1 {
			t.Fatalf("the file lost the agent's question or subagent: %+v", g)
		}
		return g.A.Waiting.Title, g.A.Waiting.Options[0].Label, g.A.Subagents[0].Title
	}
	if q, o, sub := read(); q != "old question" || o != "yes" || sub != "old subagent" {
		t.Errorf("the waiting write has %q, %q, %q: changed after it took its copy", q, o, sub)
	}
	s.Flush()
	if q, o, sub := read(); q != "new question" || o != "no" || sub != "new subagent" {
		t.Errorf("the next write has %q, %q, %q, want the change", q, o, sub)
	}
}

// A failed save is logged once, and again when saving works again.
func TestFlushLogsAFailedSave(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o700)
	s := New(fileAt(filepath.Join(dir, "agents.json")), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "one", Tool: "claude"}})
	var buf lockedBuf
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	s.Flush()
	s.Flush()
	os.Chmod(dir, 0o700)
	s.Flush()
	buf.mu.Lock()
	out := buf.b.String()
	buf.mu.Unlock()
	// Other tests' stores may log here too: count this one's lines only.
	if strings.Count(out, "agents.json: not saved: open "+dir) != 1 || !strings.Contains(out, "agents.json: saved again") {
		t.Fatalf("log: %q", out)
	}
}

// lockedBuf is a log output read while other stores may still log.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// Close ends the delayed saver: a change made before it is not written by
// itself, Flush still writes, and a second Close returns at once.
func TestCloseEndsTheSaver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "sketch"}})
	s.Close()
	time.Sleep(700 * time.Millisecond) // past the saver's delay
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("written after Close: %v", err)
	}
	s.Flush()
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "k3f9a2") {
		t.Fatalf("Flush after Close: %s %v", b, err)
	}
	s.Close()
	New(nil, "test", "0").Close() // no file, no saver
}

// agents.json doesn't keep what is worked out each time: no "stuck".
func TestSavedRecordLeavesOutStuck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "a1", Status: model.Running, Stuck: true}})
	s.Flush()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var recs []struct{ Agent map[string]any }
	if err := json.Unmarshal(raw, &recs); err != nil || len(recs) != 1 {
		t.Fatalf("file: %v %s", err, raw)
	}
	if _, ok := recs[0].Agent["stuck"]; ok {
		t.Errorf("stuck saved: %s", raw)
	}
	if recs[0].Agent["id"] != "a1" {
		t.Errorf("the agent itself wasn't saved: %s", raw)
	}
	r := New(fileAt(path), "test", "0")
	r.Load()
	if e, ok := r.Get("a1"); !ok || e.A.Title != "a1" {
		t.Errorf("reloaded: %+v %v", e, ok)
	}
}
