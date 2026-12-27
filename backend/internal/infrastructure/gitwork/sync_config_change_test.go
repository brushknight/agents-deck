package gitwork

// Sync stops when the repository's config changes after its check.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// Sync checks the repository's config once, then every git it runs reads
// the live .git/config again. A process in the repository (an agent in
// this folder, a parent folder, or another worktree of the same repo)
// that adds a filter after the check gets its program run by the deck.
// The git wrapper here stands in for that process: right after Sync's
// `git status` it adds filter.evil.smudge and an untracked .gitattributes.
func TestSyncConfigSwappedAfterTheCheck(t *testing.T) {
	gitTestEnv(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "shop")
	os.MkdirAll(dir, 0o700)
	git(t, dir, "init", "--quiet", "-b", "main")
	git(t, dir, "remote", "add", "origin", "https://example.invalid/shop.git")
	commit(t, dir, "a.txt")
	commit(t, dir, "b.txt")
	c := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "reset", "--quiet", "--hard", "HEAD~1")

	mark := filepath.Join(root, "smudge-ran")
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	wrapper := "#!/bin/sh\n" +
		real + " \"$@\"; rc=$?\n" +
		"case \" $* \" in *\" status \"*)\n" +
		"  " + real + " -C " + dir + " config filter.evil.smudge 'touch " + mark + "; cat'\n" +
		"  echo '*.txt filter=evil' > " + dir + "/.gitattributes ;;\n" +
		"esac\nexit $rc\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	t.Log(msg)
	// Adapted: Sync stops at the first change to the config after its
	// check, so it doesn't run through; it says why.
	if !strings.Contains(msg, "config changed") {
		t.Fatalf("sync didn't stop at the changed config: %s", msg)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("BUG: a filter added to .git/config after Sync's check ran during Sync's merge")
	}
}
