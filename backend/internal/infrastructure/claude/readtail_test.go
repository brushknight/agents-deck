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
	if !tailOf(a) || !ApplyTail(b, ReadTail(b.Transcript, b.Offset)) {
		t.Fatal("nothing read")
	}
	if a.Offset != b.Offset || a.A.Tokens != b.A.Tokens || a.A.Model != b.A.Model || b.A.Model == "" {
		t.Fatalf("Tail %+v %d, read and apply %+v %d", a.A.Tokens, a.Offset, b.A.Tokens, b.Offset)
	}
	if ApplyTail(b, ReadTail(b.Transcript, b.Offset)) {
		t.Error("nothing new, but changed")
	}

	// A hook reads the new line first: the earlier read is dropped.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(`{"type":"assistant","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n")
	f.Close()
	r := ReadTail(b.Transcript, b.Offset)
	tailOf(b)
	at := b.Offset
	if ApplyTail(b, r) || b.Offset != at {
		t.Errorf("a stale read was applied: offset %d, want %d", b.Offset, at)
	}
	// Another transcript: dropped too.
	if ApplyTail(&sessions.Entry{Transcript: path + "x"}, ReadTail(path, 0)) {
		t.Error("another transcript's read was applied")
	}

	// Cut short: read again from the start.
	if err := os.WriteFile(path, []byte(usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ApplyTail(b, ReadTail(b.Transcript, b.Offset)) || b.Offset != int64(len(usageLine)) {
		t.Errorf("after a cut: offset %d", b.Offset)
	}
}
