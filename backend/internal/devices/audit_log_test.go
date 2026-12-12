package devices

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An audit line that can't be written is said once in the service log, with
// the action, and once more when lines are written again.
func TestAuditFailuresAreLogged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	dir := filepath.Join(t.TempDir(), "d")
	os.Mkdir(dir, 0o700)
	a := &Audit{Path: filepath.Join(dir, "audit.log")}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })

	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	a.Log(AuditEntry{Device: "small-board-aa02", Action: "POST /v1/agents/k3f9a2/answer", Status: 204})
	a.Log(AuditEntry{Device: "web", Action: "POST /v1/agents/k3f9a2/interrupt", Status: 204})
	os.Chmod(dir, 0o700)
	a.Log(AuditEntry{Device: "web", Action: "POST /v1/agents/k3f9a2/focus", Status: 204})

	got := buf.String()
	want := "audit log: not written: open audit.log: permission denied (small-board-aa02 POST /v1/agents/k3f9a2/answer)\n" +
		"audit log: written again\n"
	if got != want {
		t.Fatalf("log:\n%s\nwant:\n%s", got, want)
	}
	if b, _ := os.ReadFile(a.Path); !strings.Contains(string(b), "/focus") || strings.Count(string(b), "\n") != 1 {
		t.Fatalf("audit log: %s", b)
	}
}

// A line that opens but can't be written (a full disk) is said too.
func TestAuditWriteFailureIsLogged(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("no /dev/full here (Linux has it)")
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	a := &Audit{Path: "/dev/full"}
	a.Log(AuditEntry{Device: "web", Action: "POST /v1/agents/k3f9a2/answer", Status: 204})
	if want := "audit log: not written: write full: no space left on device (web POST /v1/agents/k3f9a2/answer)\n"; buf.String() != want {
		t.Fatalf("log %q, want %q", buf.String(), want)
	}
}
