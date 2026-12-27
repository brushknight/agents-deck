package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// On macOS the default data folder, under any name, keeps its keys in the
// Keychain even with the guard value set and the mark file in it: unset,
// the folder itself, a symlink to it, and the same path in other case.
// (The keystore is only chosen here, never used: no Keychain call runs.)
func TestDefaultFolderNeverKeepsKeysInFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	def := filepath.Join(home, ".local", "share", "agents-terminal")
	if err := os.MkdirAll(def, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(testguard.Env, "run-1a2b")
	if err := os.WriteFile(filepath.Join(def, paths.TestDeckFile), []byte("run-1a2b"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "deck-link")
	if err := os.Symlink(def, link); err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(home, ".local", "share", "Agents-Terminal")
	for _, d := range []string{"", def, def + "/", link, upper} {
		t.Setenv("AGENTSTERM_HOME", d)
		if d == upper {
			if _, err := os.Stat(upper); err != nil {
				continue // a case-sensitive disk: another folder
			}
		}
		if dir := paths.TestDeckKeys(); dir != "" {
			t.Errorf("AGENTSTERM_HOME=%q: keys in files in %s", d, dir)
		}
		if _, ok := (Config{}).keystore().(pki.Keychain); !ok {
			t.Errorf("AGENTSTERM_HOME=%q: keystore %T, want the Keychain", d, Config{}.keystore())
		}
	}
}
