package resultsfs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R4a: a tracked symlink (to a file outside) shows its link text only, and
// an index entry under a symlinked folder that leads outside isn't read.
func TestRecheck4Symlinks(t *testing.T) {
	for _, symlinks := range []string{"true", "false"} {
		base := t.TempDir()
		write(t, filepath.Join(base, "out", "outside.txt"), "TOPSECRET_OUTSIDE\n")
		top := filepath.Join(base, "repo")
		_ = os.MkdirAll(top, 0o755)
		rcgit(t, top, "init", "-q", "-b", "main")
		rcgit(t, top, "config", "core.symlinks", symlinks)
		write(t, filepath.Join(top, "sub", "outside.txt"), "inner\n")
		write(t, filepath.Join(top, "file"), "x\n")
		if err := os.Symlink(filepath.Join(base, "out", "outside.txt"), filepath.Join(top, "ln")); err != nil {
			t.Fatal(err)
		}
		rcgit(t, top, "add", ".")
		rcgit(t, top, "commit", "-q", "-m", "first")
		// swap: sub becomes a link to the outside folder; file becomes a link too
		_ = os.RemoveAll(filepath.Join(top, "sub"))
		_ = os.Symlink(filepath.Join(base, "out"), filepath.Join(top, "sub"))
		_ = os.Remove(filepath.Join(top, "file"))
		_ = os.Symlink(filepath.Join(base, "out", "outside.txt"), filepath.Join(top, "file"))
		_ = os.Remove(filepath.Join(top, "ln"))
		_ = os.Symlink(filepath.Join(base, "out", "outside.txt")+"x", filepath.Join(top, "ln"))
		var r Reader
		r.Home = t.TempDir()
		d, err := r.Diff(context.Background(), top)
		t.Logf("symlinks=%s err %v\n%s", symlinks, err, d.Text)
		if strings.Contains(d.Text, "TOPSECRET_OUTSIDE") {
			t.Errorf("symlinks=%s: diff followed a link outside", symlinks)
		}
		s, err := r.Summary(context.Background(), top)
		t.Logf("summary %v %+v", err, s.Changed)
	}
}

// R4b: rename detection with an untracked file; status names stay inside.
func TestRecheck4Rename(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), strings.Repeat("line\n", 50))
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	_ = os.Rename(filepath.Join(top, "a.txt"), filepath.Join(top, "b.txt"))
	rcgit(t, top, "add", "-A")
	var r Reader
	r.Home = t.TempDir()
	s, err := r.Summary(context.Background(), top)
	if err != nil || len(s.Changed) != 1 || s.Changed[0].Status != "renamed" {
		t.Errorf("rename: %v %+v", err, s.Changed)
	}
	d, err := r.Diff(context.Background(), top)
	if err != nil {
		t.Errorf("diff with a rename refused: %v\n%s", err, d.Text)
	}
}

// R4c: a removed line that starts with "-- " reads as a "--- " header.
func TestRecheck4ContentLooksLikeHeader(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "schema.sql"), "-- copied from ../old/schema.sql\nCREATE TABLE a (id int);\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, "schema.sql"), "CREATE TABLE a (id int);\n")
	var r Reader
	r.Home = t.TempDir()
	if d, err := r.Diff(context.Background(), top); err != nil {
		t.Errorf("an ordinary SQL diff is refused: %v %q", err, d.Text)
	}
}
