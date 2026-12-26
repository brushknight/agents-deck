package gitwork

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "--quiet", "-m", name)
}

// State says what isn't pushed; Sync puts another clone on the commit,
// and leaves one with changes of its own alone.
func TestStateAndSync(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	ctx := context.Background()
	root := t.TempDir()
	remote := filepath.Join(root, "r.git")
	git(t, root, "init", "--quiet", "--bare", "-b", "main", remote)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	git(t, root, "clone", "--quiet", remote, a)
	git(t, a, "switch", "--quiet", "-c", "main")
	commit(t, a, "one")
	git(t, a, "push", "--quiet", "-u", "origin", "main")
	git(t, root, "clone", "--quiet", remote, b)

	if w, _ := State(ctx, filepath.Join(root)); w.Commit != "" {
		t.Errorf("not a repository: %+v", w)
	}
	commit(t, a, "two")
	w, err := State(ctx, a)
	if err != nil || !strings.Contains(w.Unpushed, "1 commits not pushed") || w.Branch != "main" {
		t.Fatalf("unpushed: %v %+v", err, w)
	}
	_ = os.WriteFile(filepath.Join(a, "loose"), []byte("x"), 0o600)
	if w, _ := State(ctx, a); !strings.Contains(w.Unpushed, "not committed") {
		t.Errorf("dirty: %+v", w)
	}
	_ = os.Remove(filepath.Join(a, "loose"))
	git(t, a, "push", "--quiet")
	w, _ = State(ctx, a)
	if w.Unpushed != "" || w.Upstream != "origin/main" {
		t.Fatalf("pushed: %+v", w)
	}
	// b has changes of its own: left alone.
	_ = os.WriteFile(filepath.Join(b, "one"), []byte("mine"), 0o600)
	if s := Sync(ctx, b, w, "attic"); !strings.Contains(s, "changes of its own") {
		t.Errorf("dirty b: %s", s)
	}
	git(t, b, "checkout", "--quiet", "--", "one")
	if s := Sync(ctx, b, w, "attic"); !strings.Contains(s, "is on main") || git(t, b, "rev-parse", "HEAD") != w.Commit {
		t.Errorf("sync: %s", s)
	}
	if s := Sync(ctx, filepath.Join(root), w, "attic"); !strings.Contains(s, "isn't in a git repository") {
		t.Errorf("no repository here: %s", s)
	}
}
