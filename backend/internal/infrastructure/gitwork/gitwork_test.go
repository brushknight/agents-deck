package gitwork

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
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
	// origin here is a folder, not an https or ssh URL: Sync doesn't fetch.
	if s := Sync(ctx, b, w, "attic"); !strings.Contains(s, "isn't an https or ssh URL") || git(t, b, "rev-parse", "HEAD") == w.Commit {
		t.Errorf("sync from a folder remote: %s", s)
	}
	git(t, b, "fetch", "--quiet")
	if s := Sync(ctx, b, w, "attic"); !strings.Contains(s, "is on main") || git(t, b, "rev-parse", "HEAD") != w.Commit {
		t.Errorf("sync: %s", s)
	}
	if s := Sync(ctx, filepath.Join(root), w, "attic"); !strings.Contains(s, "isn't in a git repository") {
		t.Errorf("no repository here: %s", s)
	}
}

// A branch is made only where origin's is at the commit exactly; an
// existing one only fast-forwards; a detached folder isn't moved.
func TestSyncOnlyFastForwards(t *testing.T) {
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
	git(t, a, "switch", "--quiet", "-c", "feat")
	commit(t, a, "two")
	git(t, a, "push", "--quiet", "-u", "origin", "feat")
	pushed := git(t, a, "rev-parse", "HEAD")
	commit(t, a, "three, only here")
	local := git(t, a, "rev-parse", "HEAD")
	git(t, root, "clone", "--quiet", remote, b)
	git(t, b, "fetch", "--quiet", filepath.Join(a, ".git"), "feat") // b has the commit, origin/feat is behind it

	if s := Sync(ctx, b, handover.Work{Branch: "feat", Commit: local}, "attic"); !strings.Contains(s, "origin's isn't at that commit") {
		t.Errorf("a branch at a commit origin doesn't have: %s", s)
	}
	if git(t, b, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatal("b moved")
	}
	if s := Sync(ctx, b, handover.Work{Branch: "feat", Commit: pushed}, "attic"); !strings.Contains(s, "is on feat") ||
		git(t, b, "rev-parse", "HEAD") != pushed {
		t.Errorf("a new branch at origin's: %s", s)
	}
	if up := git(t, b, "rev-parse", "--abbrev-ref", "feat@{upstream}"); up != "origin/feat" {
		t.Errorf("the new branch's upstream: %q", up)
	}
	if st := git(t, b, "status", "--porcelain"); st != "" {
		t.Errorf("the folder after the move: %q", st)
	}
	// An existing branch here, behind: checked out and moved on.
	git(t, b, "switch", "--quiet", "main")
	git(t, b, "update-ref", "refs/heads/feat", pushed+"~1")
	if s := Sync(ctx, b, handover.Work{Branch: "feat", Commit: pushed}, "attic"); !strings.Contains(s, "is on feat") ||
		git(t, b, "rev-parse", "HEAD") != pushed || git(t, b, "symbolic-ref", "--short", "HEAD") != "feat" {
		t.Errorf("a branch here behind: %s", s)
	}
	if st := git(t, b, "status", "--porcelain"); st != "" {
		t.Errorf("the folder after the move: %q", st)
	}
	git(t, b, "switch", "--quiet", "--detach", "main")
	if s := Sync(ctx, b, handover.Work{Commit: pushed}, "attic"); !strings.Contains(s, "wasn't on a branch") {
		t.Errorf("detached: %s", s)
	}
}

// A repository whose own config names a program isn't synced; nor one
// with .git/info/attributes.
func TestSyncRefusesProgramConfig(t *testing.T) {
	for key, want := range map[string]bool{
		"filter.lfs.clean": true, "remote.origin.uploadpack": true, "url.https://x.y/.insteadof": true,
		"core.sshcommand": true, "includeif.gitdir:/x/.path": true, "diff.foo.textconv": true, "merge.ours.driver": true,
		"credential.helper": true, "protocol.file.allow": true, "core.hookspath": true,
		"remote.origin.url": false, "branch.main.merge": false, "core.autocrlf": false, "user.name": false,
	} {
		if programKey(key) != want {
			t.Errorf("programKey(%q) = %v", key, !want)
		}
	}
	for u, want := range map[string]bool{"https://example.com/r.git": true, "ssh://git@example.com/r": true, "git@example.com:r.git": true,
		"/srv/r.git": false, "file:///srv/r": false, "ext::sh -c x": false, "-u x": false, "http://example.com/r": false} {
		if fetchURL(u) != want {
			t.Errorf("fetchURL(%q) = %v", u, !want)
		}
	}
}

// A folder, a folder below it and another worktree of the repository have
// one common folder; another repository has its own.
func TestCommonDir(t *testing.T) {
	gitTestEnv(t)
	root := t.TempDir()
	a := filepath.Join(root, "a")
	if err := os.MkdirAll(filepath.Join(a, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, a, "init", "--quiet", "-b", "main")
	commit(t, a, "one")
	git(t, a, "worktree", "add", "--quiet", filepath.Join(root, "wt"), "-b", "side")
	other := filepath.Join(root, "other")
	_ = os.MkdirAll(other, 0o700)
	git(t, other, "init", "--quiet", "-b", "main")
	ca, _ := CommonDir(a)
	for _, f := range []string{filepath.Join(a, "sub"), filepath.Join(root, "wt")} {
		if c, ok := CommonDir(f); !ok || c != ca {
			t.Errorf("%s: %s, want %s", f, c, ca)
		}
	}
	if c, _ := CommonDir(other); c == ca {
		t.Error("another repository shares the common folder")
	}
	if _, ok := CommonDir(root); ok {
		t.Error("not a repository, yet a common folder")
	}
}
