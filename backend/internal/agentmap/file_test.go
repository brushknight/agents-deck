package agentmap

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A positions.json that is there but can't be read is set aside, and the
// next save writes a new one beside it.
func TestOpenSetsAnUnreadableFileAside(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "positions.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"zoom":1,"agents":{}}`), 0o000); err != nil {
		t.Fatal(err)
	}
	p, err := Open(path, filepath.Join(dir, "map-views.json"))
	if err == nil || len(p.Spots()) != 0 {
		t.Fatalf("unreadable file: %v %+v", err, p.Spots())
	}
	if bad, _ := filepath.Glob(path + ".bad-*"); len(bad) != 1 {
		t.Errorf("unreadable file not kept: %v", bad)
	}
}
