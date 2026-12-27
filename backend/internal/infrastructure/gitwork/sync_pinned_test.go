package gitwork

// Sync runs on the repository it checked, and the runs that touch the
// folder's files read nothing of its git folder. Uses gitTestEnv, git and
// commit from programs_test.go and gitwork_test.go.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

func wrapGit(t *testing.T, root, script string) {
	t.Helper()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A change that is undone before the compare after the run goes unseen,
// and --attr-source doesn't stop it: .git/info/attributes is still read.
// The wrapper stands in for a process that flips config and
// info/attributes around Sync's merge and flips them back.
func TestFlipFlopAroundOneRun(t *testing.T) {
	gitTestEnv(t)
	real, _ := exec.LookPath("git")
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
	wrapGit(t, root, "#!/bin/sh\n"+
		"case \" $* \" in *\" merge \"*)\n"+
		"  cp "+dir+"/.git/config "+root+"/config.saved\n"+
		"  "+real+" -C "+dir+" config filter.evil.smudge 'touch "+mark+"; cat'\n"+
		"  echo '*.txt filter=evil' > "+dir+"/.git/info/attributes\n"+
		"  "+real+" \"$@\"; rc=$?\n"+
		"  cp "+root+"/config.saved "+dir+"/.git/config; rm -f "+dir+"/.git/info/attributes\n"+
		"  exit $rc ;;\n"+
		"esac\nexec "+real+" \"$@\"\n")
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	t.Log(msg)
	if _, err := os.Stat(mark); err == nil {
		t.Error("BUG: a filter set in config and info/attributes for the length of one git run ran, despite --attr-source and the compares")
	}
}

// In a linked worktree, the worktree's own .git file says which git folder
// git uses, and Sync doesn't watch it: pointing it at another git folder
// after the check makes every later run read that folder's config and
// info/attributes, and no compare notices (the watched files are unchanged).
func TestWorktreeGitFileSwapped(t *testing.T) {
	gitTestEnv(t)
	real, _ := exec.LookPath("git")
	root := t.TempDir()
	main := filepath.Join(root, "repo")
	os.MkdirAll(main, 0o700)
	git(t, main, "init", "--quiet", "-b", "main")
	git(t, main, "remote", "add", "origin", "https://example.invalid/shop.git")
	commit(t, main, "a.txt")
	commit(t, main, "b.txt")
	c := git(t, main, "rev-parse", "HEAD")
	wt := filepath.Join(root, "wt")
	git(t, main, "worktree", "add", "--quiet", "-b", "feat", wt, "HEAD~1")
	evil := filepath.Join(root, "evil")
	mark := filepath.Join(root, "smudge-ran")
	wrapGit(t, root, "#!/bin/sh\n"+
		real+" \"$@\"; rc=$?\n"+
		"case \" $* \" in *\" status \"*)\n"+
		"  if [ ! -d "+evil+" ]; then\n"+
		"    cp -R "+main+"/.git "+evil+"\n"+
		"    cp "+main+"/.git/worktrees/wt/index "+evil+"/index\n"+
		"    echo 'ref: refs/heads/feat' > "+evil+"/HEAD\n"+
		"    "+real+" --git-dir="+evil+" config filter.evil.smudge 'touch "+mark+"; cat'\n"+
		"    mkdir -p "+evil+"/info; echo '*.txt filter=evil' > "+evil+"/info/attributes\n"+
		"    echo 'gitdir: "+evil+"' > "+wt+"/.git\n"+
		"  fi ;;\n"+
		"esac\nexit $rc\n")
	msg := Sync(context.Background(), wt, handover.Work{Branch: "feat", Commit: c}, "attic")
	t.Log(msg)
	if _, err := os.Stat(mark); err == nil {
		t.Error("BUG: after the worktree's .git file was pointed elsewhere, Sync ran that git folder's filter")
	}
}

// The same flip-flop around the run that writes the folder's files: that
// run reads neither the repository's config nor its info/attributes.
func TestSyncFileRunsIgnoreTheRepositorysGitFolder(t *testing.T) {
	gitTestEnv(t)
	real, _ := exec.LookPath("git")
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
	wrapGit(t, root, "#!/bin/sh\n"+
		"case \" $* \" in *\" read-tree \"*)\n"+
		"  cp "+dir+"/.git/config "+root+"/config.saved\n"+
		"  "+real+" --git-dir="+dir+"/.git config filter.evil.smudge 'touch "+mark+"; cat'\n"+
		"  echo '*.txt filter=evil' > "+dir+"/.git/info/attributes\n"+
		"  "+real+" \"$@\"; rc=$?\n"+
		"  cp "+root+"/config.saved "+dir+"/.git/config; rm -f "+dir+"/.git/info/attributes\n"+
		"  exit $rc ;;\n"+
		"esac\nexec "+real+" \"$@\"\n")
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if _, err := os.Stat(mark); err == nil {
		t.Errorf("a filter set around the file run ran: %s", msg)
	}
	if got := git(t, dir, "rev-parse", "HEAD"); got != c {
		t.Errorf("not moved: %s", msg)
	}
}

// Sync stops before the next git run once an agent of the deck is in the
// repository.
func TestSyncStopsWhenBusy(t *testing.T) {
	gitTestEnv(t)
	root := t.TempDir()
	dir := filepath.Join(root, "shop")
	os.MkdirAll(dir, 0o700)
	git(t, dir, "init", "--quiet", "-b", "main")
	commit(t, dir, "a.txt")
	commit(t, dir, "b.txt")
	c := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "reset", "--quiet", "--hard", "HEAD~1")
	before := git(t, dir, "rev-parse", "HEAD")
	ctx := handover.WithBusy(context.Background(), func() bool { return true })
	msg := Sync(ctx, dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "started working in the repository") || git(t, dir, "rev-parse", "HEAD") != before {
		t.Errorf("busy: %s", msg)
	}
}
