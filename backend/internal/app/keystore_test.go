package app

import (
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// A deck a test runs in a data folder of its own keeps its keys in that
// folder: the end-to-end decks have device listeners, and the guard keeps
// them off the login Keychain.
func TestTestDeckKeepsKeysInItsFolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	ks, ok := Config{}.keystore().(pki.FileKeystore)
	if !ok || ks.Dir != filepath.Join(dir, "keys") {
		t.Fatalf("keystore %#v, want a file keystore in %s", Config{}.keystore(), filepath.Join(dir, "keys"))
	}
	given := pki.FileKeystore{Dir: t.TempDir()}
	if got := (Config{Keystore: given}).keystore(); got != given {
		t.Errorf("a given keystore was replaced: %#v", got)
	}
}
