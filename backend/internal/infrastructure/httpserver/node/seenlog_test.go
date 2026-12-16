package node

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
)

// Calls from another machine that ran but couldn't be kept as run are said
// in the log once, with the file's base name, and once more when they are
// kept again.
func TestSeenSaveFailureLoggedOnce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	m := &Manager{}
	m.Dir = t.TempDir()
	seen := filepath.Join(m.Dir, "outbox-seen")
	os.MkdirAll(seen, 0o700)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })

	from := devices.Device{Name: "studio-mac"}
	os.Chmod(seen, 0o500)
	t.Cleanup(func() { os.Chmod(seen, 0o700) })
	m.rmu.Lock()
	m.runOnce(from, map[string]machines.Answer{}, machines.Call{Key: "k1"})
	m.runOnce(from, map[string]machines.Answer{}, machines.Call{Key: "k2"})
	os.Chmod(seen, 0o700)
	m.runOnce(from, map[string]machines.Answer{}, machines.Call{Key: "k3"})
	m.rmu.Unlock()

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "node: calls from studio-mac: keeping which ran failed: open ") ||
		!strings.HasSuffix(lines[0], ": permission denied") ||
		strings.Contains(lines[0], "/") ||
		lines[1] != "node: calls from studio-mac: kept again" {
		t.Fatalf("log:\n%s", buf.String())
	}
}
