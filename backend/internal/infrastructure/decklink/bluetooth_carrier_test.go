package decklink

import (
	"os"
	"path/filepath"
	"testing"

	carrier "github.com/brushknight/agents-deck/backend/internal/infrastructure/ble"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/ble/bletest"
)

// The names these tests had when the carrier and the fake helper lived in
// this package: the tests run on the real helper code (the carrier) with
// the fake helper as its radio.
type (
	Central   = carrier.Central
	fakeBoard = bletest.Board
)

const (
	NotHere   = carrier.NotHere
	EnvHelper = carrier.EnvHelper
	fakeEnv   = bletest.Env
)

func fakeHelper(dir string) { bletest.Helper(dir) }
func Find() string          { return carrier.Find() }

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
