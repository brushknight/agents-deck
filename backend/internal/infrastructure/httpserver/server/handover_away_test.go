package server

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// handed-away.json that can't be read now is left as it is; one that
// doesn't parse is set aside and the list starts again.
func TestHandedAwayFileCarefulRead(t *testing.T) {
	dir := t.TempDir()
	a := &awayFile{path: filepath.Join(dir, "handed-away.json")}
	a.Mark("s1", "attic")
	if !a.Was("s1", "attic") {
		t.Fatal("a session handed over isn't kept")
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		before, _ := os.ReadFile(a.path)
		if err := os.Chmod(a.path, 0o000); err != nil {
			t.Fatal(err)
		}
		a.Mark("s2", "loft")
		a.Clear("s1")
		if err := os.Chmod(a.path, 0o600); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.ReadFile(a.path); string(after) != string(before) {
			t.Fatalf("an unreadable file was saved over:\n%s\nnow\n%s", before, after)
		}
	}
	if err := os.WriteFile(a.path, []byte(`{"s1 attic":`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Mark("s3", "attic")
	if !a.Was("s3", "attic") || a.Was("s1", "attic") {
		t.Fatal("a broken file wasn't started again")
	}
	aside, _ := filepath.Glob(a.path + ".bad-*")
	if len(aside) != 1 {
		t.Fatalf("the broken file wasn't set aside: %v", aside)
	}
}
