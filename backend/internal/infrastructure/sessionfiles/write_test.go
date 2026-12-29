package sessionfiles

// Writing a conversation never touches another one, and undo puts back
// what was there.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

func sha256Hex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// oneFile is the manifest and the fetch of a conversation that is only a
// transcript, body; its list gives sum as the hash ("": body's).
func oneFile(t *testing.T, session string, body []byte, sum string) (handover.Manifest, func(int64) ([]byte, error)) {
	t.Helper()
	f := fileOf("", body)
	if sum != "" {
		f.SHA256 = sum
	}
	path, a := makeArchive(t, []tarEntry{{name: session + ".jsonl", body: body}, listEntry(f)})
	return handover.Manifest{SessionID: session, Files: 1, Bytes: int64(len(body)), Archive: a}, fetchFrom(path)
}

// A failed handover into a session id that already exists here deletes
// the conversation that was here (undo removes, it doesn't restore).
func TestUndoDeletesAnExistingTranscript(t *testing.T) {
	dir := t.TempDir()
	cwd := "/work/shop"
	sid := "0f6c1e2a-1111-2222-3333-444455556666"
	proj := filepath.Join(dir, handover.ProjectDir(cwd))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(proj, 0o700))
	orig := filepath.Join(proj, sid+".jsonl")
	must(os.WriteFile(orig, []byte("the conversation that was here\n"), 0o600))

	sent := []byte("attacker\n")
	m, fetch := oneFile(t, sid, sent, sha256Hex([]byte("other")))
	_, err := Write(dir, cwd, m, fetch)
	if err == nil {
		t.Fatal("hash mismatch accepted")
	}
	if _, err := os.Stat(orig); err == nil {
		t.Log("original kept")
	} else {
		t.Errorf("BUG: the transcript that was here before the failed handover is gone: %v", err)
	}
}

// A successful handover overwrites another conversation of the same
// project folder: the source picks the session id.
func TestOverwritesAnotherSession(t *testing.T) {
	dir := t.TempDir()
	cwd := "/work/shop"
	sid := "0f6c1e2a-1111-2222-3333-444455556666"
	proj := filepath.Join(dir, handover.ProjectDir(cwd))
	_ = os.MkdirAll(proj, 0o700)
	orig := filepath.Join(proj, sid+".jsonl")
	_ = os.WriteFile(orig, []byte("local live conversation\n"), 0o600)
	sent := []byte("{\"type\":\"user\",\"message\":\"planted\"}\n")
	m, fetch := oneFile(t, sid, sent, "")
	if _, err := Write(dir, cwd, m, fetch); !errors.Is(err, ErrExists) {
		t.Errorf("writing over a session here: %v, want ErrExists", err)
	}
	got, _ := os.ReadFile(orig)
	if string(got) == string(sent) {
		t.Errorf("BUG: an existing session's transcript was replaced by the other machine's: %q", got)
	}
}
