package sessionfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// A move back sets the old copy aside: Undo puts it back, Keep drops it;
// a crash leaves staged files, which Sweep removes, and a copy set aside
// with nothing in its place, which Sweep puts back.
func TestWriteBackUndoKeepSweep(t *testing.T) {
	dir := t.TempDir()
	cwd := "/work/shop"
	sid := "0f6c1e2a-1111-2222-3333-444455556666"
	proj := filepath.Join(dir, handover.ProjectDir(cwd))
	old := filepath.Join(proj, sid+".jsonl")
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	write(old, "old copy\n")
	write(filepath.Join(proj, sid, "subagents", "a.jsonl"), "old side\n")
	sent := []byte("new copy\n")
	h := sha256.Sum256(sent)
	m := handover.Manifest{SessionID: sid, Files: []handover.File{{Path: "", Size: int64(len(sent)), SHA256: hex.EncodeToString(h[:])}}}
	fetch := func(int, int64) ([]byte, error) { return sent, nil }
	if _, err := Write(dir, cwd, m, fetch); err != ErrExists {
		t.Fatalf("plain write over a copy: %v", err)
	}
	if _, err := WriteBack(dir, cwd, m, fetch); err != nil {
		t.Fatal(err)
	}
	if read(old) != "new copy\n" {
		t.Fatalf("not placed: %q", read(old))
	}
	if _, err := os.Stat(filepath.Join(proj, sid)); err == nil {
		t.Error("the old side folder is still in place")
	}
	if err := Undo(dir, cwd, sid); err != nil {
		t.Fatal(err)
	}
	if read(old) != "old copy\n" || read(filepath.Join(proj, sid, "subagents", "a.jsonl")) != "old side\n" {
		t.Fatalf("undo didn't put the old copy back: %q", read(old))
	}
	if _, err := WriteBack(dir, cwd, m, fetch); err != nil {
		t.Fatal(err)
	}
	// A Sweep while the move back runs (another deck starting) leaves the
	// copy set aside alone: its lock is held until Keep or Undo.
	Sweep(dir)
	if _, err := os.Stat(filepath.Join(proj, backupPrefix+sid, sid+".jsonl")); err != nil || read(old) != "new copy\n" {
		t.Fatalf("a Sweep during a move back touched it: %v, %q", err, read(old))
	}
	if err := Keep(dir, cwd, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(proj, backupPrefix+sid)); err == nil {
		t.Error("keep left the old copy")
	}

	// A crash: staged files, and a copy set aside with nothing in its place.
	write(filepath.Join(proj, stagePrefix+sid+"-abc", sid+".jsonl"), "half\n")
	os.Remove(old)
	write(filepath.Join(proj, backupPrefix+sid, sid+".jsonl"), "set aside\n")
	past := time.Now().Add(-2 * time.Minute) // older than a handover just starting
	for _, d := range []string{stagePrefix + sid + "-abc", backupPrefix + sid} {
		if err := os.Chtimes(filepath.Join(proj, d), past, past); err != nil {
			t.Fatal(err)
		}
	}
	Sweep(dir)
	if _, err := os.Stat(filepath.Join(proj, stagePrefix+sid+"-abc")); err == nil {
		t.Error("staged files stayed")
	}
	if read(old) != "set aside\n" {
		t.Errorf("the copy set aside wasn't put back: %q", read(old))
	}
}
