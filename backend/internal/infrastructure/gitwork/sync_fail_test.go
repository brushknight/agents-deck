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

// symbolicRefFails is a git wrapper that fails the symbolic-ref that
// moves HEAD (not the one that reads it).
func symbolicRefFails(t *testing.T, root string) {
	t.Helper()
	real, _ := exec.LookPath("git")
	wrapGit(t, root, "#!/bin/sh\ncase \" $* \" in *\" symbolic-ref -m \"*) echo 'fatal: made-up failure' >&2; exit 128 ;; esac\nexec "+real+" \"$@\"\n")
}

// A branch here already at the commit, not checked out: a read-tree that
// fails after writing, or a symbolic-ref that fails after the files moved,
// puts the files back, and the folder stays on its branch.
func TestSyncLocalBranchAtTheCommitFails(t *testing.T) {
	for _, sub := range []string{"read-tree", "symbolic-ref"} {
		t.Run(sub, func(t *testing.T) {
			dir, head, c := shopAt(t, true)
			git(t, dir, "branch", "feature", c)
			if sub == "read-tree" {
				failing(t, filepath.Dir(dir), sub, true)
			} else {
				symbolicRefFails(t, filepath.Dir(dir))
			}
			msg := Sync(context.Background(), dir, handover.Work{Branch: "feature", Commit: c}, "attic")
			if !strings.Contains(msg, "git "+sub+" failed") || !strings.Contains(msg, "left as it is") {
				t.Fatalf("said: %s", msg)
			}
			os.RemoveAll(filepath.Join(filepath.Dir(dir), "bin"))
			unchanged(t, dir, head)
			if b := git(t, dir, "symbolic-ref", "--short", "HEAD"); b != "main" {
				t.Errorf("on %s now", b)
			}
		})
	}
}

// A branch here behind the commit, not checked out: when the switch to it
// fails, the files go back and so does the branch.
func TestSyncLocalBranchBehindSwitchFails(t *testing.T) {
	dir, head, c := shopAt(t, true)
	git(t, dir, "branch", "feature", head)
	symbolicRefFails(t, filepath.Dir(dir))
	msg := Sync(context.Background(), dir, handover.Work{Branch: "feature", Commit: c}, "attic")
	if !strings.Contains(msg, "git symbolic-ref failed") || !strings.Contains(msg, "left as it is") {
		t.Fatalf("said: %s", msg)
	}
	os.RemoveAll(filepath.Join(filepath.Dir(dir), "bin"))
	unchanged(t, dir, head)
	if f := git(t, dir, "rev-parse", "feature"); f != head {
		t.Errorf("feature moved to %s", f)
	}
}

// A new branch, made where origin's is at the commit: when the switch to
// it fails, the files go back and the new branch is taken out again.
func TestSyncNewBranchSwitchFails(t *testing.T) {
	dir, head, c := shopAt(t, true)
	git(t, dir, "update-ref", "refs/remotes/origin/feature", c)
	symbolicRefFails(t, filepath.Dir(dir))
	msg := Sync(context.Background(), dir, handover.Work{Branch: "feature", Commit: c}, "attic")
	if !strings.Contains(msg, "git symbolic-ref failed") || !strings.Contains(msg, "left as it is") {
		t.Fatalf("said: %s", msg)
	}
	os.RemoveAll(filepath.Join(filepath.Dir(dir), "bin"))
	unchanged(t, dir, head)
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "refs/heads/feature").Output(); err == nil {
		t.Errorf("the new branch is still there, at %s", out)
	}
}

// git stopped before the read-tree ran (an agent got in): no file
// changed, and Sync says the folder was left as it is, not that its files
// couldn't be put back.
func TestSyncStoppedBeforeTheReadTreeIsLeftAsItIs(t *testing.T) {
	dir, head, c := shopAt(t, true)
	root := filepath.Dir(dir)
	flag := filepath.Join(root, "agent-in")
	real, _ := exec.LookPath("git")
	wrapGit(t, root, "#!/bin/sh\ncase \" $* \" in *\" merge-base \"*) : > "+flag+" ;; esac\nexec "+real+" \"$@\"\n")
	ctx := handover.WithBusy(context.Background(), func() bool { _, err := os.Stat(flag); return err == nil })
	msg := Sync(ctx, dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "left as it is") || strings.Contains(msg, "put back") {
		t.Fatalf("said: %s", msg)
	}
	os.RemoveAll(filepath.Join(root, "bin"))
	unchanged(t, dir, head)
}

// A put-back that fails with git's index.lock left behind names the lock.
func TestSyncPutBackNamesTheIndexLock(t *testing.T) {
	dir, _, c := shopAt(t, true)
	real, _ := exec.LookPath("git")
	root := filepath.Dir(dir)
	once := filepath.Join(root, "read-tree-ran")
	lock := filepath.Join(dir, ".git", "index.lock")
	wrapGit(t, root, "#!/bin/sh\n"+
		"case \" $* \" in *\" read-tree \"*)\n"+
		"  if [ ! -e "+once+" ]; then : > "+once+"; "+real+" \"$@\" >/dev/null 2>&1; else : > "+lock+"; fi\n"+
		"  echo 'fatal: made-up failure' >&2; exit 128 ;;\n"+
		"esac\nexec "+real+" \"$@\"\n")
	msg := Sync(context.Background(), dir, handover.Work{Branch: "main", Commit: c}, "attic")
	if !strings.Contains(msg, "couldn't all be put back") || !strings.Contains(msg, lock) {
		t.Fatalf("said: %s", msg)
	}
}

// The review's proof: a failure on the local-branch path that says
// "left as it is" leaves the folder as it is.
func TestReviewLocalBranchFailsPutBack(t *testing.T) {
	for _, sub := range []string{"read-tree", "symbolic-ref"} {
		t.Run(sub, func(t *testing.T) {
			dir, head, c := shopAt(t, true)
			git(t, dir, "branch", "feature", c) // local branch already at c
			if sub == "read-tree" {
				failing(t, filepath.Dir(dir), sub, true)
			} else { // only the symbolic-ref that moves HEAD, not the query before it
				real, _ := exec.LookPath("git")
				wrapGit(t, filepath.Dir(dir), "#!/bin/sh\ncase \" $* \" in *\" symbolic-ref -m \"*) echo 'fatal: made-up failure' >&2; exit 128 ;; esac\nexec "+real+" \"$@\"\n")
			}
			msg := Sync(context.Background(), dir, handover.Work{Branch: "feature", Commit: c}, "attic")
			t.Logf("said: %s", msg)
			if strings.Contains(msg, "left as it is") {
				unchanged(t, dir, head) // fails: the folder has b.txt / changes
			}
		})
	}
}
