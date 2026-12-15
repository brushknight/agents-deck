package hats

import (
	"os"
	"path/filepath"
	"testing"
)

// A hat set here is seen at once, even when config.json keeps its size and
// its time: the book drops what it read, it doesn't trust the file's stamp.
func TestSetIsSeenWithTheSameSizeAndTime(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := &Book{Path: cfg}
	dir := "/made-up/dev/app"
	if err := b.Set(dir, "cap", "teal", false); err != nil {
		t.Fatal(err)
	}
	if h := b.For(dir); h.Color != "teal" {
		t.Fatalf("teal: %+v", h)
	}
	st, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Set(dir, "cap", "pink", false); err != nil { // same length: same size
		t.Fatal(err)
	}
	if err := os.Chtimes(cfg, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if h := b.For(dir); h.Color != "pink" {
		t.Errorf("after the set: %+v", h)
	}
}
