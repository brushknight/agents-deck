package devices

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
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

// Each field of a line keeps at most MaxAuditField bytes, cut on a whole
// character and marked with the length it had; a short field is untouched.
func TestAuditFieldsAreCapped(t *testing.T) {
	if MaxAuditField != 512 {
		t.Errorf("MaxAuditField is %d; docs/protocol.md says 512", MaxAuditField)
	}
	a := &Audit{Path: filepath.Join(t.TempDir(), "audit.log")}
	long := strings.Repeat("é", MaxAuditField) // 2 bytes each: the cut falls inside one
	a.Log(AuditEntry{Device: long, Action: "POST /v1/" + long, Status: 403, Detail: long})
	a.Log(AuditEntry{Device: "web", Action: "POST /v1/order", Status: 204, Detail: strings.Repeat("d", MaxAuditField)})
	b, err := os.ReadFile(a.Path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines", len(lines))
	}
	var e AuditEntry
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string][2]string{"device": {e.Device, long}, "action": {e.Action, "POST /v1/" + long}, "detail": {e.Detail, long}} {
		got, was := f[0], f[1]
		mark := " [cut: " + strconv.Itoa(len(was)) + " bytes]"
		body, ok := strings.CutSuffix(got, mark)
		if !ok || len(body) > MaxAuditField || len(body) < MaxAuditField-3 || !utf8.ValidString(body) || !strings.HasPrefix(was, body) {
			t.Errorf("%s: %d bytes, ends %q", name, len(got), got[max(0, len(got)-40):])
		}
	}
	if err := json.Unmarshal([]byte(lines[1]), &e); err != nil || e.Detail != strings.Repeat("d", MaxAuditField) || e.Device != "web" {
		t.Errorf("a field of exactly MaxAuditField bytes was changed: %+v", e)
	}
}
