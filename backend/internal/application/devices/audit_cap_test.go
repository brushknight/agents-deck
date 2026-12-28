package devices

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rename stands in for filestore.Rename, which the deck passes.
func rename(from, to string) error { return os.Rename(from, to) }

// The audit log has a cap: past it, the file moves to audit.log.1 and a new
// one starts, so it takes at most about twice the cap however much is
// logged (S-03 in the security review).
func TestAuditLogIsCapped(t *testing.T) {
	dir := t.TempDir()
	a := &Audit{Path: filepath.Join(dir, "audit.log"), MaxBytes: 4 << 10, Rotate: rename}
	for i := 0; i < 500; i++ {
		a.Log(AuditEntry{Device: "192.0.2.9", Action: "join", Status: 401, Detail: strings.Repeat("x", 200)})
	}
	cur, err := os.Stat(a.Path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(a.Path + ".1")
	if err != nil {
		t.Fatal("no audit.log.1: ", err)
	}
	if cur.Size() >= a.MaxBytes || old.Size() > a.MaxBytes+1024 {
		t.Fatalf("audit.log %d bytes, audit.log.1 %d bytes, cap %d", cur.Size(), old.Size(), a.MaxBytes)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Fatalf("%d files, want audit.log and audit.log.1", len(ents))
	}
}

// With no cap set, the default applies; without Rotate nothing is moved.
func TestAuditLogDefaultCap(t *testing.T) {
	a := &Audit{Path: filepath.Join(t.TempDir(), "audit.log")}
	if a.max() != DefaultAuditMax {
		t.Fatalf("max %d", a.max())
	}
	a.MaxBytes = 10
	a.Log(AuditEntry{Device: "local", Action: "x"})
	if _, err := os.Stat(a.Path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("moved without Rotate: %v", err)
	}
}

// A move aside that fails is said once in the service log, not at every
// line, and that it works again is said once too.
func TestAuditRotateFailureIsSaidOnce(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	fail := true
	a := &Audit{Path: filepath.Join(t.TempDir(), "audit.log"), MaxBytes: 10, Rotate: func(from, to string) error {
		if fail {
			return errors.New("made-up failure")
		}
		return rename(from, to)
	}}
	for i := 0; i < 20; i++ {
		a.Log(AuditEntry{Device: "local", Action: "x"})
	}
	if n := strings.Count(buf.String(), "not moved aside"); n != 1 {
		t.Fatalf("said %d times:\n%s", n, buf.String())
	}
	fail = false
	a.Log(AuditEntry{Device: "local", Action: "x"})
	a.Log(AuditEntry{Device: "local", Action: "x"})
	if n := strings.Count(buf.String(), "moved aside again"); n != 1 {
		t.Fatalf("recovery said %d times:\n%s", n, buf.String())
	}
}
