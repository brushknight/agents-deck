package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// tailOf reads e's rollout log and folds it in, as the watcher does.
func tailOf(e *sessions.Entry) bool { return Tail(e.Transcript, e.TranscriptTail).Apply(e) }

func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

const (
	userLine     = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"add a health check"}]}}`
	startedLine  = `{"type":"event_msg","payload":{"type":"task_started"}}`
	completeLine = `{"type":"event_msg","payload":{"type":"task_complete"}}`
)

// The source reads what the log gained since the agent's offset, and only
// that: a second read after more lines moves the offset to the end and
// counts the new turn once.
func TestSourceReportsAsTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	appendLines(t, path, userLine, startedLine, completeLine)
	e := &sessions.Entry{Transcript: path}
	var src sessions.Source = Source{}
	if !src.Read(e.Transcript, e.TranscriptTail).Apply(e) {
		t.Fatal("first read: no change")
	}
	st, _ := os.Stat(path)
	if e.Offset != st.Size() || e.A.Turns != 1 || e.A.Status != model.Idle || e.A.Unseen {
		t.Fatalf("first read: offset %d of %d, %+v", e.Offset, st.Size(), e.A)
	}
	appendLines(t, path, userLine, startedLine)
	if !src.Read(e.Transcript, e.TranscriptTail).Apply(e) {
		t.Fatal("second read: no change")
	}
	st, _ = os.Stat(path)
	if e.Offset != st.Size() || e.A.Turns != 2 || e.A.Status != model.Running {
		t.Fatalf("second read: offset %d of %d, %+v", e.Offset, st.Size(), e.A)
	}
	if src.Read(e.Transcript, e.TranscriptTail).Apply(e) {
		t.Error("nothing new: no change")
	}
	// A finished turn read while watching is news.
	appendLines(t, path, completeLine)
	tailOf(e)
	if e.A.Status != model.Idle || !e.A.Unseen {
		t.Fatalf("finished while watched: %+v", e.A)
	}
}

// Reading touches no agent: until Apply, the entry is as it was.
func TestTailReadsWithoutTheAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	appendLines(t, path, userLine, startedLine)
	e := &sessions.Entry{Transcript: path}
	r := Tail(e.Transcript, e.TranscriptTail)
	if e.Offset != 0 || e.A.Status != "" || e.A.Turns != 0 {
		t.Fatalf("read changed the agent: %+v offset %d", e.A, e.Offset)
	}
	if !r.Apply(e) || e.A.Status != model.Running {
		t.Fatalf("apply: %+v", e.A)
	}
}

// A read taken for another place in the log, or another log, than the
// agent's now is dropped: the next read takes it.
func TestTailReadForAnotherPlaceIsDropped(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	appendLines(t, path, userLine, startedLine)
	e := &sessions.Entry{Transcript: path}
	r := Tail(e.Transcript, e.TranscriptTail)
	tailOf(e) // the lines were taken meanwhile
	turns, off := e.A.Turns, e.Offset
	if r.Apply(e) || e.A.Turns != turns || e.Offset != off {
		t.Fatalf("a stale read was applied: turns %d, offset %d", e.A.Turns, e.Offset)
	}
	other := filepath.Join(dir, "other.jsonl")
	appendLines(t, other, userLine)
	r = Tail(other, e.TranscriptTail)
	if r.Apply(e) || e.A.Turns != turns {
		t.Fatalf("another log's read was applied: turns %d", e.A.Turns)
	}
}

// A log shorter than the agent's offset (cut, or replaced by a new thread's)
// is read again from its start: the partial line and the offset of the old
// one go, and the first line of the new one parses.
func TestTailStartsOverOnAShorterLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	appendLines(t, path, startedLine)
	e := &sessions.Entry{Transcript: path}
	e.Offset = 1 << 20
	e.Pending = `{"type":"event_msg","payload":{"ty`
	e.SetUsage("m1", "gpt-test", model.Tokens{Input: 7})
	if !tailOf(e) {
		t.Fatal("no change")
	}
	st, _ := os.Stat(path)
	if e.Offset != st.Size() || e.Pending != "" || e.Usage != nil {
		t.Fatalf("not started over: offset %d of %d, pending %q, usage %v", e.Offset, st.Size(), e.Pending, e.Usage)
	}
	if e.A.Status != model.Running {
		t.Fatalf("the new log's first line: %+v", e.A)
	}
	// Cut to nothing: started over, nothing to read.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.Pending = "left over"
	if tailOf(e) || e.Offset != 0 || e.Pending != "" {
		t.Fatalf("empty log: offset %d, pending %q", e.Offset, e.Pending)
	}
}

// A line written in two parts is read once it ends.
func TestTailKeepsAPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(startedLine[:20]), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &sessions.Entry{Transcript: path}
	if tailOf(e) || e.Pending != startedLine[:20] || e.Offset != 20 {
		t.Fatalf("partial: pending %q offset %d", e.Pending, e.Offset)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(startedLine[20:] + "\n")
	f.Close()
	if !tailOf(e) || e.Pending != "" || e.A.Status != model.Running {
		t.Fatalf("completed: pending %q %+v", e.Pending, e.A)
	}
}

// A log that can't be read changes nothing.
func TestTailOfAMissingLog(t *testing.T) {
	e := &sessions.Entry{Transcript: filepath.Join(t.TempDir(), "gone.jsonl")}
	e.Offset, e.Pending = 42, "x"
	if tailOf(e) || e.Offset != 42 || e.Pending != "x" {
		t.Fatalf("offset %d pending %q", e.Offset, e.Pending)
	}
}

// A log read again from its start after a reset is history, as a first read
// is: a turn that finished in it isn't news.
func TestTailAfterAResetIsHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	appendLines(t, path, userLine, startedLine, completeLine)
	e := &sessions.Entry{Transcript: path}
	e.Offset = 1 << 20 // the old log was longer
	if !tailOf(e) {
		t.Fatal("no change")
	}
	if e.A.Status != model.Idle || e.A.Unseen {
		t.Fatalf("a finished turn read again was news: %+v", e.A)
	}
}
