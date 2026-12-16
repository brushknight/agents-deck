package pki

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A test never reaches the login Keychain: every call panics before the
// security tool runs. Tests keep keys in a FileKeystore. The tool here is a
// fake that notes each run, so this test is safe even when the guard is
// gone: it then fails, and the login Keychain is still untouched.
func TestGuardKeepsTestsOffTheKeychain(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	fake := filepath.Join(dir, "security")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$@\" >> '"+ran+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := securityBin
	securityBin = fake
	t.Cleanup(func() { securityBin = old })

	k := DefaultKeystore(dir)
	for name, f := range map[string]func(){
		"load":   func() { k.Load("ca-key") },
		"save":   func() { k.Save("ca-key", []byte("x")) },
		"delete": func() { k.Delete("ca-key") },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "the login Keychain") {
					t.Errorf("%s: %v", name, r)
				}
			}()
			f()
		}()
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("the security tool ran:\n%s", b)
	}
}
