package claude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

// tailOf reads e's transcript from its tail and folds what it read into e,
// as the deck does under the store's lock.
func tailOf(e *sessions.Entry) bool { return Tail(e.Transcript, e.TranscriptTail).Apply(e) }

// Through the sessions port, a transcript reads as a catch-up reads it, a
// report taken at an older place is dropped, and the next read goes on from
// where the last one ended.
func TestSourceReportsAsTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	var src sessions.Source = Source{}
	a, b := &sessions.Entry{Transcript: path}, &sessions.Entry{Transcript: path}
	stale := src.Read(b.Transcript, b.TranscriptTail)
	if !catchUp(a) || !src.Read(b.Transcript, b.TranscriptTail).Apply(b) {
		t.Fatal("nothing read")
	}
	if a.Offset != b.Offset || a.A.Tokens != b.A.Tokens || a.A.Model != b.A.Model {
		t.Errorf("a catch-up %+v at %d, the source %+v at %d", a.A.Tokens, a.Offset, b.A.Tokens, b.Offset)
	}
	if stale.Apply(b) {
		t.Error("a report read at an older place was applied")
	}

	// A second message: the next read starts where the first ended.
	second := `{"type":"assistant","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":3,"cache_creation_input_tokens":4}}}` + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(second); err != nil {
		t.Fatal(err)
	}
	f.Close()
	before := b.A.Tokens
	if !src.Read(b.Transcript, b.TranscriptTail).Apply(b) {
		t.Fatal("the second message was not read")
	}
	want := before
	want.Input, want.Output, want.CacheRead, want.CacheWrite = want.Input+1, want.Output+2, want.CacheRead+3, want.CacheWrite+4
	if size := int64(len(usageLine) + len(second)); b.Offset != size || b.A.Tokens != want {
		t.Errorf("after the second read: %+v at %d, want %+v at %d", b.A.Tokens, b.Offset, want, size)
	}
}
