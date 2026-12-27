package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSeparate(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", "")
	if Separate() {
		t.Error("the default data folder counted as a test deck")
	}
	t.Setenv("AGENTSTERM_HOME", defaultData())
	if Separate() {
		t.Error("AGENTSTERM_HOME set to the default folder counted as a test deck")
	}
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if !Separate() {
		t.Error("a data folder of its own isn't a test deck")
	}
}

// The default folder under another name is still the default folder: a
// symlink to it, or the same path in another case where the disk ignores
// case.
func TestSeparateSeesThroughAliases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	def := defaultData()
	link := filepath.Join(home, "link")
	upper := filepath.Join(home, ".local", "share", "AGENTS-TERMINAL")

	// While the default folder doesn't exist yet.
	if err := os.Symlink(def, link); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSTERM_HOME", upper)
	if runtime.GOOS == "darwin" && Separate() {
		t.Error("the default folder in other case counted as separate (before it exists)")
	}

	if err := os.MkdirAll(def, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSTERM_HOME", link)
	if Separate() {
		t.Error("a symlink to the default folder counted as separate")
	}
	t.Setenv("AGENTSTERM_HOME", def+"/")
	if Separate() {
		t.Error("the default folder with a trailing slash counted as separate")
	}
	t.Setenv("AGENTSTERM_HOME", upper)
	if _, err := os.Stat(upper); err == nil && Separate() {
		t.Error("the default folder in other case (same folder on this disk) counted as separate")
	}
	other := filepath.Join(home, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSTERM_HOME", other)
	if !Separate() {
		t.Error("a folder of its own isn't separate")
	}
}
