package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// testDeck makes a data folder of its own marked as a test's deck, with
// AGENTSTERM_TEST_GUARD set to the mark's value.
func testDeck(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	t.Setenv(testguard.Env, "run-1a2b")
	if err := os.WriteFile(filepath.Join(dir, paths.TestDeckFile), []byte("run-1a2b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A deck a test made in a data folder of its own keeps its keys in that
// folder: the end-to-end decks have device listeners, and the guard keeps
// them off the login Keychain.
func TestTestDeckKeepsKeysInItsFolder(t *testing.T) {
	dir := testDeck(t)
	ks, ok := Config{}.keystore().(pki.FileKeystore)
	if !ok || ks.Dir != filepath.Join(dir, "keys") {
		t.Fatalf("keystore %#v, want a file keystore in %s", Config{}.keystore(), filepath.Join(dir, "keys"))
	}
	given := pki.FileKeystore{Dir: t.TempDir()}
	if got := (Config{Keystore: given}).keystore(); got != given {
		t.Errorf("a given keystore was replaced: %#v", got)
	}
}

// Without every part of the mark, a deck uses the platform's store.
func TestKeysInFilesNeedTheWholeMark(t *testing.T) {
	isFiles := func() bool { _, ok := Config{}.keystore().(pki.FileKeystore); return ok }
	for name, undo := range map[string]func(t *testing.T, dir string){
		"no guard value": func(t *testing.T, dir string) { t.Setenv(testguard.Env, "") },
		"another value":  func(t *testing.T, dir string) { t.Setenv(testguard.Env, "run-other") },
		"no mark file":   func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, paths.TestDeckFile)) },
		"no data folder": func(t *testing.T, dir string) { t.Setenv("AGENTSTERM_HOME", "") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := testDeck(t)
			undo(t, dir)
			// (On Linux and Windows the platform's store is a file
			// keystore anyway; it must then be the default one.)
			if paths.TestDeckKeys() != "" || (isFiles() && (Config{}).keystore() != pki.DefaultKeystore(paths.Data())) {
				t.Errorf("keys in files without the whole mark")
			}
		})
	}
}
