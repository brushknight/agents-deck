package claude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

const usageLine = `{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":500}}}` + "\n"

// Read without the lock, folded in under it: the same as Tail. A read taken
// before someone else moved the agent on is dropped, and a cut transcript
// starts over.
func TestReadTailThenApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	a, b := &sessions.Entry{Transcript: path}, &sessions.Entry{Transcript: path}
	if !tailOf(a) || !ApplyTail(b, ReadTail(b.Transcript, b.TranscriptTail)) {
		t.Fatal("nothing read")
	}
	if a.Offset != b.Offset || a.A.Tokens != b.A.Tokens || a.A.Model != b.A.Model || b.A.Model == "" {
		t.Fatalf("Tail %+v %d, read and apply %+v %d", a.A.Tokens, a.Offset, b.A.Tokens, b.Offset)
	}
	if ApplyTail(b, ReadTail(b.Transcript, b.TranscriptTail)) {
		t.Error("nothing new, but changed")
	}

	// A hook reads the new line first: the earlier read is dropped.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"type":"assistant","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n")
	f.Close()
	r := ReadTail(b.Transcript, b.TranscriptTail)
	tailOf(b)
	at := b.Offset
	if ApplyTail(b, r) || b.Offset != at {
		t.Errorf("a stale read was applied: offset %d, want %d", b.Offset, at)
	}
	// Another transcript: dropped too.
	if ApplyTail(&sessions.Entry{Transcript: path + "x"}, ReadTail(path, sessions.TranscriptTail{})) {
		t.Error("another transcript's read was applied")
	}

	// Cut short: read again from the start.
	if err := os.WriteFile(path, []byte(usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ApplyTail(b, ReadTail(b.Transcript, b.TranscriptTail)) || b.Offset != int64(len(usageLine)) {
		t.Errorf("after a cut: offset %d", b.Offset)
	}
}

// A read is folded in only where it was taken: one taken before a Stop hook
// ended the reply in progress (the offset is the same, the reply is not) is
// dropped, so the reply the hook made the answer never comes back.
func TestReadTailDroppedWhenTheReplyMoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	reply := `{"type":"assistant","timestamp":"2026-12-01T10:00:00Z","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"text","text":"made-up reply"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(reply), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &sessions.Entry{Transcript: path}
	tailOf(e)
	if e.Answer != "made-up reply" {
		t.Fatalf("reply so far %q", e.Answer)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"type":"assistant","timestamp":"2026-12-01T10:00:01Z","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"text","text":"more"}]}}` + "\n")
	f.Close()
	r := ReadTail(e.Transcript, e.TranscriptTail)
	if !CommitAnswer(e) || e.Answer != "" { // the Stop hook, at the same offset
		t.Fatal("nothing committed")
	}
	if ApplyTail(e, r) || e.Answer != "" {
		t.Errorf("a read from before the hook was applied: reply so far %q", e.Answer)
	}
}

// A catch-up keeps the replies of the last few finished turns: when the
// latest ones are only Markdown rules or fences (no text left), the last
// real answer still becomes the agent's answer. keepEnded (4) covers up to
// three such turns in a row at the end of a read.
func TestCatchUpAnswerSkipsRuleOnlyReplies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	turn := func(n int, text string) string {
		return `{"type":"user","timestamp":"2026-12-01T10:00:00Z","message":{"content":"step"}}` + "\n" +
			`{"type":"assistant","timestamp":"2026-12-01T10:00:0` + string(rune('0'+n)) + `Z","message":{"id":"m` + string(rune('0'+n)) +
			`","model":"claude-opus-5-5","stop_reason":"end_turn","content":[{"type":"text","text":` + text + `}]}}` + "\n"
	}
	data := turn(1, `"made-up real answer"`) + turn(2, `"---"`) + turn(3, `"`+"```"+`"`) + turn(4, `"***"`)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &sessions.Entry{Transcript: path}
	tailOf(e)
	if e.A.LastAnswer != "made-up real answer" {
		t.Errorf("last answer %q, want the last real one", e.A.LastAnswer)
	}
}
