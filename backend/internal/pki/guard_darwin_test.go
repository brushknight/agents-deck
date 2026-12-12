package pki

import (
	"strings"
	"testing"
)

// A test never reaches the login Keychain: every call panics before
// /usr/bin/security runs. Tests keep keys in a FileKeystore.
func TestGuardKeepsTestsOffTheKeychain(t *testing.T) {
	k := DefaultKeystore(t.TempDir())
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
}
