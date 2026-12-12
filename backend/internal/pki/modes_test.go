//go:build !windows

package pki

import (
	"os"
	"path/filepath"
	"testing"
)

// Each file the CA writes has its mode, also over a file of another mode
// left from before: the keys owner-only, the certificates readable.
func TestFileModes(t *testing.T) {
	ca, dir, _ := newCA(t)
	keys := filepath.Join(dir, "keys")
	cert, key := filepath.Join(dir, "s.pem"), filepath.Join(dir, "s.key")
	// Files of the wrong mode where the server's go: they are replaced.
	os.WriteFile(cert, []byte("made-up"), 0o600)
	os.WriteFile(key, []byte("made-up"), 0o644)
	if _, err := ca.ServerCert(cert, key, []string{"deck.local", "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	keyFiles, _ := filepath.Glob(filepath.Join(keys, "*"))
	if len(keyFiles) == 0 {
		t.Fatal("no CA key file")
	}
	want := map[string]os.FileMode{
		filepath.Join(dir, "ca.pem"): 0o644,
		cert:                         0o644,
		key:                          0o600,
	}
	for _, f := range keyFiles {
		want[f] = 0o600
	}
	for f, mode := range want {
		st, err := os.Stat(f)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: mode %v, want %v", filepath.Base(f), st.Mode().Perm(), mode)
		}
	}
}
