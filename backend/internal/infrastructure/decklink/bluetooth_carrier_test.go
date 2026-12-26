package decklink

import (
	"os"
	"path/filepath"
	"testing"
)

// sockDir is a new folder for the fake helper's unix sockets, removed after
// the test. It is in the temp folder ($TMPDIR), not in t.TempDir(): that
// path carries the test's name, and a socket path must stay under 104 bytes
// (macOS; 108 on Linux).
func sockDir(t *testing.T, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if p := filepath.Join(dir, "crash.sock"); len(p) >= 104 {
		t.Fatalf("the temp folder is too long for a unix socket (%d bytes: %s): set TMPDIR to a shorter one", len(p), p)
	}
	return dir
}
