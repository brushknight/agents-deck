package resultsfs

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
)

// Only headers are checked: content that looks like one is left alone,
// and names are read as git writes them.
func TestSafeHeaders(t *testing.T) {
	for _, c := range []struct {
		name string
		diff string
		safe bool
	}{
		{"a removed SQL comment", "diff --git a/schema.sql b/schema.sql\nindex 1..2 100644\n--- a/schema.sql\n+++ b/schema.sql\n@@ -1,2 +1 @@\n--- copied from ../old/schema.sql\n CREATE TABLE a (id int);\n", true},
		{"an added line like a header", "diff --git a/n.md b/n.md\n--- a/n.md\n+++ b/n.md\n@@ -0,0 +1 @@\n+++ ../../etc/passwd\n", true},
		{"a name with spaces and dots", "diff --git a/notes .. draft.md b/notes .. draft.md\n--- a/notes .. draft.md\t\n+++ b/notes .. draft.md\t\n@@ -1 +1 @@\n-a\n+b\n", true},
		{"a new file", "diff --git a/x.txt b/x.txt\nnew file mode 100644\n--- /dev/null\n+++ b/x.txt\n@@ -0,0 +1 @@\n+x\n", true},
		{"a quoted name", "diff --git \"a/tab\\there.txt\" \"b/tab\\there.txt\"\n--- \"a/tab\\there.txt\"\n+++ \"b/tab\\there.txt\"\n@@ -1 +1 @@\n-a\n+b\n", true},
		{"a binary file", "diff --git a/i.png b/i.png\nindex 1..2 100644\nBinary files a/i.png and b/i.png differ\n", true},
		{"a rename", "diff --git a/old name.txt b/new name.txt\nsimilarity index 90%\nrename from old name.txt\nrename to new name.txt\n", true},
		{"a second file after content", "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n--- x\ndiff --git a/../out b/../out\n--- a/../out\n+++ b/../out\n", false},
		{"a path up", "diff --git a/web/../../outside.txt b/web/../../outside.txt\n--- a/web/../../outside.txt\n+++ b/web/../../outside.txt\n", false},
		{"a quoted path up", "diff --git \"a/..\\t/x\" \"b/..\\t/x\"\n--- \"a/../x\"\n+++ \"b/../x\"\n", false},
		{"a rename up", "diff --git a/a b/c\nrename from a\nrename to ../c\n", false},
		{"a .git part", "diff --git a/.git/config b/.git/config\n--- a/.git/config\n+++ b/.git/config\n", false},
		{"a mode change up", "diff --git a/../x b/../x\nold mode 100644\nnew mode 100755\n", false},
		{"a header git doesn't write", "diff --git a/a b/a\n--- a\n+++ b/a\n", false},
	} {
		if got := safeHeaders(c.diff); got != c.safe {
			t.Errorf("%s: safe %v, want %v", c.name, got, c.safe)
		}
	}
}

// A diff with a name of spaces and dots is read; one whose index leads
// outside the folder is refused with its own error, not the one about
// programs.
func TestPathEscapeHasItsOwnError(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "notes .. draft.md"), "a\n")
	write(t, filepath.Join(top, "web", "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, "notes .. draft.md"), "b\n")
	var r Reader
	r.Home = t.TempDir()
	if d, err := r.Diff(context.Background(), top); err != nil {
		t.Fatalf("a name with spaces and dots: %v %q", err, d.Text)
	}
	blob := rcgit(t, top, "rev-parse", "HEAD:web/a.txt")
	craftIndex(t, filepath.Join(top, ".git", "index"), blob, "web/../../outside.txt", "web/a.txt")
	_, err := r.Diff(context.Background(), top)
	if !errors.Is(err, port.ErrPathOutside) || errors.Is(err, port.ErrUnsafeRepo) {
		t.Errorf("an index entry outside the folder: %v", err)
	}
}
