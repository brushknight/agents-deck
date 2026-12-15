package memory

import "testing"

// A transcript keeps every line, in order, and only its own.
func TestTranscripts(t *testing.T) {
	var m Transcripts
	if m.Has("a1") || m.Read("a1") != "" {
		t.Fatal("a transcript before any line")
	}
	for _, v := range []map[string]string{{"type": "user"}, {"type": "system"}} {
		if err := m.Append("a1", v); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Has("a1") || m.Has("b1") {
		t.Fatalf("has a1 %v, b1 %v", m.Has("a1"), m.Has("b1"))
	}
	if got, want := m.Read("a1"), "{\"type\":\"user\"}\n{\"type\":\"system\"}\n"; got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	if err := m.Append("a1", func() {}); err == nil {
		t.Error("a value that isn't JSON was kept")
	}
}
