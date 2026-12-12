package claude

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

// Through the sessions port, a transcript reads as Tail reads it, and a
// report taken at an older place is dropped.
func TestSourceReportsAsTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(usageLine), 0o600); err != nil {
		t.Fatal(err)
	}
	var src sessions.Source = Source{}
	a, b := &sessions.Entry{Transcript: path}, &sessions.Entry{Transcript: path}
	stale := src.Read(b.Transcript, b.TranscriptTail)
	if !Tail(a) || !src.Read(b.Transcript, b.TranscriptTail).Apply(b) {
		t.Fatal("nothing read")
	}
	if a.Offset != b.Offset || a.A.Tokens != b.A.Tokens || a.A.Model != b.A.Model {
		t.Errorf("Tail %+v at %d, the source %+v at %d", a.A.Tokens, a.Offset, b.A.Tokens, b.Offset)
	}
	if stale.Apply(b) {
		t.Error("a report read at an older place was applied")
	}
}
