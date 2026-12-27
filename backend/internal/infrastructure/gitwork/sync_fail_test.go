package gitwork

// A git run that fails in the middle of Sync leaves the folder as it was.
// Uses gitTestEnv, git, commit and wrapGit from the other tests.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// failing is a git wrapper that runs the real git, except for the first
// run of sub (a git subcommand), which fails: after running it when after
// is set (git wrote, then stopped), before it otherwise.
func failing(t *testing.T, root, sub string, after bool) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	once := filepath.Join(root, sub+"-failed")
	run := ""
	if after {
		run = real + " \"$@\" >/dev/null 2>&1; "
	}
	wrapGit(t, root, "#!/bin/sh\n"+
		"case \" $* \" in *\" "+sub+" \"*)\n"+
		"  if [ ! -e "+once+" ]; then : > "+once+"; "+run+"echo 'fatal: made-up failure of "+sub+"' >&2; exit 128; fi ;;\n"+
		"esac\nexec "+real+" \"$@\"\n")
}

// shopAt is a clone on main at its first commit, whose second commit c it
// has (as an object) or not (fetched would be needed), origin an https URL.
func shopAt(t *testing.T, has bool) (dir, head, c string) {
	t.Helper()
	gitTestEnv(t)
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.MkdirAll(src, 0o700)
	git(t, src, "init", "--quiet", "-b", "main")
	commit(t, src, "a.txt")
	head = git(t, src, "rev-parse", "HEAD")
	if !has {
		dir = filepath.Join(root, "shop")
		git(t, root, "clone", "--quiet", src, dir)
	}
	commit(t, src, "b.txt")
	c = git(t, src, "rev-parse", "HEAD")
	if has {
		dir = filepath.Join(root, "shop")
		git(t, root, "clone", "--quiet", src, dir)
		git(t, dir, "reset", "--quiet", "--hard", head)
	}
	git(t, dir, "remote", "set-url", "origin", "https://example.invalid/shop.git")
	return dir, head, c
}

// unchanged: the folder is on head, clean, with only head's files.
func unchanged(t *testing.T, dir, head string) {
	t.Helper()
	if h := git(t, dir, "rev-parse", "HEAD"); h != head {
		t.Errorf("HEAD moved to %s", h)
	}
	if s := git(t, dir, "status", "--porcelain"); s != "" {
		t.Errorf("the folder has changes now:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
		t.Error("b.txt, of the commit it didn't move to, is in the folder")
	}
}

func TestSyncFetchFails(t *testing.T) {
	dir, head, c := shopAt(t, false)
	failing(t, filepath.Dir(dir), "fetch", false)
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "git fetch here failed") || !strings.Contains(msg, "made-up failure") || !strings.Contains(msg, "left as it is") {
		t.Fatalf("said: %s", msg)
	}
	unchanged(t, dir, head)
}

func TestSyncReadTreeFails(t *testing.T) {
	for _, after := range []bool{false, true} {
		dir, head, c := shopAt(t, true)
		failing(t, filepath.Dir(dir), "read-tree", after)
		msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
		if !strings.Contains(msg, "git read-tree failed") || !strings.Contains(msg, "made-up failure") || !strings.Contains(msg, "left as it is") {
			t.Fatalf("after %v said: %s", after, msg)
		}
		os.RemoveAll(filepath.Join(filepath.Dir(dir), "bin"))
		unchanged(t, dir, head)
	}
}

// update-ref fails after the files moved: they are put back on head.
func TestSyncUpdateRefFails(t *testing.T) {
	dir, head, c := shopAt(t, true)
	failing(t, filepath.Dir(dir), "update-ref", false)
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "git update-ref failed") || !strings.Contains(msg, "left as it is") {
		t.Fatalf("said: %s", msg)
	}
	os.RemoveAll(filepath.Join(filepath.Dir(dir), "bin"))
	unchanged(t, dir, head)
}

// The files can't be put back (the second read-tree fails too, before it
// runs): Sync says so, rather than that the folder was left as it is.
func TestSyncPutBackFails(t *testing.T) {
	dir, head, c := shopAt(t, true)
	real, _ := exec.LookPath("git")
	root := filepath.Dir(dir)
	once := filepath.Join(root, "read-tree-ran")
	wrapGit(t, root, "#!/bin/sh\n"+
		"case \" $* \" in *\" read-tree \"*)\n"+
		"  if [ ! -e "+once+" ]; then : > "+once+"; "+real+" \"$@\" >/dev/null 2>&1; fi\n"+
		"  echo 'fatal: made-up failure' >&2; exit 128 ;;\n"+
		"esac\nexec "+real+" \"$@\"\n")
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "git read-tree failed") || !strings.Contains(msg, "couldn't all be put back") || strings.Contains(msg, "left as it is") {
		t.Fatalf("said: %s", msg)
	}
	if h := git(t, dir, "rev-parse", "HEAD"); h != head {
		t.Errorf("HEAD moved to %s", h)
	}
}
