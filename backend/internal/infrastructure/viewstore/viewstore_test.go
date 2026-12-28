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

func TestTriesSurviveARestart(t *testing.T) {
	f := files(t)
	m, err := f.Attempts()
	if err != nil || len(m.Machines) != 0 {
		t.Fatalf("no file: %v %v", m, err)
	}
	until := time.Unix(5000, 0).UTC()
	m.Machines["studio"] = viewpass.Attempts{Wrong: 2, Locks: 1, LockedUntil: until}
	m.All = viewpass.Budget{Recent: []time.Time{until}, Locks: 2, LockedUntil: until}
	m.Marks = viewpass.Marks{Reset: until, ResetBy: "local"}
	if err := f.SaveAttempts(m); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(f.Tries); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
	got, err := Files{Password: f.Password, Tries: f.Tries}.Attempts()
	if err != nil || got.Machines["studio"].Wrong != 2 || !got.Machines["studio"].LockedUntil.Equal(until) ||
		got.All.Locks != 2 || !got.All.LockedUntil.Equal(until) || len(got.All.Recent) != 1 ||
		!got.Marks.Reset.Equal(until) || got.Marks.ResetBy != "local" {
		t.Fatalf("read back %+v, %v", got, err)
	}
}

// aside lists what was set aside next to path.
func aside(t *testing.T, path string) []string {
	t.Helper()
	got, err := filepath.Glob(path + ".bad-*")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// VA-04 of the security review. Both files used to be read with
// filestore.ReadJSON, which sets a file aside on any error. For these two
// that turned one bad read into "no lock" and "no password". Now a file
// that can't be read, or isn't what this version wrote, is an error and
// stays exactly where and as it is.
func TestAFileThatCantBeReadIsLeftAsItIs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without permission")
	}
	f := files(t)
	until := time.Unix(5000, 0).UTC()
	if err := f.SaveAttempts(viewpass.Tries{Machines: map[string]viewpass.Attempts{"studio": {Locks: 7, LockedUntil: until}}}); err != nil {
		t.Fatal(err)
	}
	v, err := viewpass.NewVerifier(password, bytes.Repeat([]byte{9}, viewpass.SaltBytes), time.Unix(1000, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SaveVerifier(v); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{f.Tries, f.Password} {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := f.Attempts(); err == nil || len(got.Machines) != 0 {
		t.Errorf("tries without permission: %+v, %v", got, err)
	} else if strings.Contains(err.Error(), filepath.Dir(f.Tries)) {
		t.Errorf("the error names the folder: %v", err)
	}
	if _, ok, err := f.Verifier(); ok || err == nil {
		t.Errorf("verifier without permission: ok=%v err=%v", ok, err)
	}
	for _, path := range []string{f.Tries, f.Password} {
		if _, err := os.Stat(path); err != nil || len(aside(t, path)) != 0 {
			t.Fatalf("%s: %v, set aside: %v", filepath.Base(path), err, aside(t, path))
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The bad moment is over: everything is as it was.
	got, err := f.Attempts()
	if err != nil || got.Machines["studio"].Locks != 7 || !got.Machines["studio"].LockedUntil.Equal(until) {
		t.Errorf("the lock after the file reads again: %+v, %v", got, err)
	}
	if back, ok, err := f.Verifier(); !ok || err != nil || !bytes.Equal(back.StoredKey, v.StoredKey) {
		t.Errorf("the verifier after the file reads again: ok=%v err=%v", ok, err)
	}
}

// The same for a file that reads but isn't one: an error, never an empty
// start, and the file stays for its owner to look at.
func TestAFileThatDoesntParseIsLeftAsItIs(t *testing.T) {
	for name, body := range map[string]string{
		"cut short":      `{"machines": {"studio": {"wrong": 4`,
		"empty":          ``,
		"not JSON":       `locks`,
		"another shape":  `{"studio": {"wrong": 4, "locks": 7}}`,
		"an unknown key": `{"machines": {}, "all": {}, "lifted": true}`,
		"two values":     `{"machines": {}} {"machines": {}}`,
		"a list":         `[]`,
	} {
		f := files(t)
		for _, path := range []string{f.Tries, f.Password} {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := f.Attempts(); err == nil || len(got.Machines) != 0 {
			t.Errorf("%s: tries %+v, %v: want an error", name, got, err)
		}
		if _, ok, err := f.Verifier(); ok || err == nil {
			t.Errorf("%s: verifier ok=%v err=%v: want none and an error", name, ok, err)
		}
		for _, path := range []string{f.Tries, f.Password} {
			if raw, err := os.ReadFile(path); err != nil || string(raw) != body || len(aside(t, path)) != 0 {
				t.Errorf("%s: %s was touched: %q, %v, aside %v", name, filepath.Base(path), raw, err, aside(t, path))
			}
		}
	}
}
