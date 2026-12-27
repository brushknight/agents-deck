package gitwork

// git never runs the folder's own programs.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

func gitTestEnv(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

// State (on the machine the agent leaves) runs a clean filter the agent's
// folder configures: the daemon runs a command the folder chose.
func TestStateRunsTheFoldersFilter(t *testing.T) {
	gitTestEnv(t)
	dir := t.TempDir()
	mark := filepath.Join(t.TempDir(), "filter-ran")
	git(t, dir, "init", "--quiet", "-b", "main")
	commit(t, dir, "a.txt")
	git(t, dir, "config", "filter.evil.clean", "touch "+mark+"; cat")
	os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=evil\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a.txt"), 0o600) // same size, new mtime: git must hash it
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "a.txt"), later, later)
	if _, err := State(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("BUG: git status in State ran the folder's filter.evil.clean")
	}
}

// Sync (on the machine the agent moves to) fetches with the folder's own
// remote.origin.uploadpack: a command the folder's config names.
func TestSyncFetchRunsTheFoldersUploadPack(t *testing.T) {
	gitTestEnv(t)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	git(t, root, "init", "--quiet", "--bare", "-b", "main", remote)
	a := filepath.Join(root, "a")
	git(t, root, "clone", "--quiet", remote, a)
	commit(t, a, "one")
	git(t, a, "push", "--quiet", "origin", "main")
	b := filepath.Join(root, "b")
	git(t, root, "clone", "--quiet", remote, b)
	commit(t, a, "two")
	git(t, a, "push", "--quiet", "origin", "main")
	c := git(t, a, "rev-parse", "HEAD")
	mark := filepath.Join(root, "uploadpack-ran")
	git(t, b, "config", "remote.origin.uploadpack", "touch "+mark+"; git-upload-pack")
	Sync(context.Background(), b, handover.Work{Branch: "main", Commit: c}, "attic")
	if _, err := os.Stat(mark); err == nil {
		t.Error("BUG: git fetch in Sync ran the folder's remote.origin.uploadpack")
	}
}

// Sync switches to the branch before it knows it can fast-forward, so a
// refused move still leaves the folder on another branch.
func TestSyncLeavesTheFolderOnAnotherBranch(t *testing.T) {
	gitTestEnv(t)
	dir := t.TempDir()
	git(t, dir, "init", "--quiet", "-b", "main")
	commit(t, dir, "base")
	git(t, dir, "switch", "--quiet", "-c", "feat")
	commit(t, dir, "local-only")
	git(t, dir, "switch", "--quiet", "main")
	commit(t, dir, "ahead")
	c := git(t, dir, "rev-parse", "HEAD")
	msg := Sync(context.Background(), dir, handover.Work{Branch: "feat", Commit: c}, "attic")
	t.Log(msg)
	if cur := git(t, dir, "symbolic-ref", "--short", "HEAD"); cur != "main" {
		t.Errorf("BUG: Sync said %q but the folder is now on %s, not main", msg, cur)
	}
}
