package feeddb

import (
	"path/filepath"
	"testing"
)

// Commits are synchronous=FULL, with F_FULLFSYNC: a crash never takes back
// a change another machine was told about.
func TestWritesAreFullySynced(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), File))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for pragma, want := range map[string]int{"synchronous": 2, "fullfsync": 1, "checkpoint_fullfsync": 1} {
		var got int
		if err := d.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %d %v, want %d", pragma, got, err, want)
		}
	}
}
