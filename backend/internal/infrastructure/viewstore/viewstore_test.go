package viewstore

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

const password = "correct horse battery"

func files(t *testing.T) Files {
	dir := t.TempDir()
	return Files{Password: filepath.Join(dir, "view-password.json"), Tries: filepath.Join(dir, "view-attempts.json")}
}

func TestVerifierIsKeptOwnerOnlyWithoutThePassword(t *testing.T) {
	f := files(t)
	if _, ok, err := f.Verifier(); ok || err != nil {
		t.Fatalf("no file: ok=%v err=%v", ok, err)
	}
	v, err := viewpass.NewVerifier(password, bytes.Repeat([]byte{9}, viewpass.SaltBytes), time.Unix(1000, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SaveVerifier(v); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.Password)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), password) {
		t.Error("the file holds the password")
	}
	if st, _ := os.Stat(f.Password); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
	// A new Files on the same folder: what a restart reads.
	got, ok, err := Files{Password: f.Password, Tries: f.Tries}.Verifier()
	if err != nil || !ok || !bytes.Equal(got.StoredKey, v.StoredKey) || !got.Set.Equal(v.Set) {
		t.Fatalf("read back: ok=%v err=%v %+v", ok, err, got)
	}
	if err := f.ClearVerifier(); err != nil {
		t.Fatal(err)
	}
	if err := f.ClearVerifier(); err != nil {
		t.Errorf("clearing twice: %v", err)
	}
	if _, ok, _ := f.Verifier(); ok {
		t.Error("a verifier after clear")
	}
}

// A broken file, or one that isn't a verifier, means viewing is off.
func TestBrokenVerifierIsNone(t *testing.T) {
	for name, body := range map[string]string{
		"cut short":    `{"v": 1, "kdf": "pbkdf2-sha`,
		"empty":        ``,
		"empty object": `{}`,
		"few rounds":   `{"v":1,"kdf":"pbkdf2-sha256","iter":1,"salt":"AAAAAAAAAAAAAAAAAAAAAA==","storedKey":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","serverKey":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}`,
	} {
		f := files(t)
		if err := os.WriteFile(f.Password, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := f.Verifier(); ok || err == nil {
			t.Errorf("%s: ok=%v err=%v, want none and an error", name, ok, err)
		}
	}
}

func TestAttemptsSurviveARestart(t *testing.T) {
	f := files(t)
	m, err := f.Attempts()
	if err != nil || len(m) != 0 {
		t.Fatalf("no file: %v %v", m, err)
	}
	until := time.Unix(5000, 0).UTC()
	m["studio"] = viewpass.Attempts{Wrong: 2, Locks: 1, LockedUntil: until}
	if err := f.SaveAttempts(m); err != nil {
		t.Fatal(err)
	}
	got, err := Files{Password: f.Password, Tries: f.Tries}.Attempts()
	if err != nil || got["studio"].Wrong != 2 || !got["studio"].LockedUntil.Equal(until) {
		t.Fatalf("read back %+v, %v", got, err)
	}
	if err := os.WriteFile(f.Tries, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Attempts(); err == nil || got == nil || len(got) != 0 {
		t.Errorf("a broken file: %v %v", got, err)
	}
}
