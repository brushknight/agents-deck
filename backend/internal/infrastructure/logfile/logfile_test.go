package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTail(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agentd.log")
	os.WriteFile(p, []byte("one\ntwo\n"), 0o600)
	if b, err := File(p).Tail(64); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("short log: %q %v", b, err)
	}
	// A longer log: only its end.
	os.WriteFile(p, []byte(strings.Repeat("a", 100)+"tail"), 0o600)
	if b, err := File(p).Tail(10); err != nil || string(b) != "aaaaaatail" {
		t.Errorf("long log: %q %v", b, err)
	}
	// No log set, or none there: an error, no bytes.
	for _, f := range []File{"", File(filepath.Join(dir, "none.log"))} {
		if b, err := f.Tail(10); err == nil || b != nil {
			t.Errorf("%q: %q %v", f, b, err)
		}
	}
}
