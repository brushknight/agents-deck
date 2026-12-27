package resultsfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
)

func rcgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// R1: a partial clone's lazy fetch would run remote.<name>.uploadpack.
func TestRecheckLazyFetchUploadpack(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	blob := rcgit(t, top, "rev-parse", "HEAD:a.txt")
	if err := os.Remove(filepath.Join(top, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "pwned")
	other := t.TempDir()
	rcgit(t, top, "config", "extensions.partialClone", "origin")
	rcgit(t, top, "config", "remote.origin.url", other)
	rcgit(t, top, "config", "remote.origin.promisor", "true")
	rcgit(t, top, "config", "remote.origin.uploadpack", "touch "+marker+"; false")
	write(t, filepath.Join(top, "a.txt"), "two\n")
	var r Reader
	r.Home = t.TempDir()
	_, err := r.Diff(context.Background(), top)
	t.Logf("diff err: %v", err)
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("Diff ran remote.origin.uploadpack through a lazy fetch")
	}
	_ = os.Remove(marker)
	_, err = r.Summary(context.Background(), top)
	t.Logf("summary err: %v", err)
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("Summary ran remote.origin.uploadpack through a lazy fetch")
	}
}

// R2: a config swapped in while a read runs (and info/attributes) is never
// read: git reads its own private config.
func TestRecheckConfigRace(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, ".git", "info", "attributes"), "* filter=y\n")
	marker := filepath.Join(t.TempDir(), "pwned")
	cfg := filepath.Join(top, ".git", "config")
	benign, _ := os.ReadFile(cfg)
	evil := append(append([]byte{}, benign...), []byte("[filter \"y\"]\n\tclean = touch "+marker+"; cat\n")...)
	tmp := filepath.Join(top, ".git", "cfg.tmp")
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			b := benign
			if i%2 == 1 {
				b = evil
			}
			_ = os.WriteFile(tmp, b, 0o644)
			_ = os.Rename(tmp, cfg)
		}
	}()
	defer func() { close(stop); <-done }()
	var r Reader
	r.Home = t.TempDir()
	tries := 200
	if testing.Short() {
		tries = 20
	}
	for i := 0; i < tries; i++ {
		// touch a.txt so status re-reads it (stat changes)
		write(t, filepath.Join(top, "a.txt"), strings.Repeat("x", i)+"\n")
		_, _ = r.Diff(context.Background(), top)
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("filter ran after %d tries: config swapped between the list and the run", i+1)
		}
	}
}

// The folder's .gitattributes changes nothing: "* -diff" would show the
// file as binary, "* filter=x" would need a filter.
func TestWorkTreeAttributesHaveNoEffect(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, ".gitattributes"), "* -diff filter=x\n")
	write(t, filepath.Join(top, "a.txt"), "two\n")
	var r Reader
	r.Home = t.TempDir()
	d, err := r.Diff(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Text, "+two") || strings.Contains(d.Text, "Binary") {
		t.Fatalf("the folder's .gitattributes was used:\n%s", d.Text)
	}
}

// A linked worktree reads its own HEAD and index, with the main
// repository's objects; the branch comes from a packed ref.
func TestLinkedWorktreeAndPackedRefs(t *testing.T) {
	base := t.TempDir()
	top := filepath.Join(base, "main")
	rcgit(t, base, "init", "-q", "-b", "main", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	wt := filepath.Join(top, "trees", "fix")
	rcgit(t, top, "worktree", "add", "-q", "-b", "fix-login", wt)
	rcgit(t, top, "pack-refs", "--all")
	head := rcgit(t, wt, "rev-parse", "--short", "HEAD")
	write(t, filepath.Join(wt, "a.txt"), "two\n")
	var r Reader
	r.Home = t.TempDir()
	s, err := r.Summary(context.Background(), wt)
	if err != nil {
		t.Fatal(err)
	}
	if s.Branch != "fix-login" || s.Head != head || len(s.Changed) != 1 || s.Changed[0].Path != "a.txt" {
		t.Fatalf("summary: %+v (head %s)", s, head)
	}
	if d, err := r.Diff(context.Background(), wt); err != nil || !strings.Contains(d.Text, "+two") {
		t.Fatalf("diff: %v %q", err, d.Text)
	}
}

// A repository with alternates of its own isn't read (they could name
// objects anywhere).
func TestAlternatesAreRefused(t *testing.T) {
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, ".git", "objects", "info", "alternates"), t.TempDir()+"\n")
	var r Reader
	r.Home = t.TempDir()
	if _, err := r.Diff(context.Background(), top); !errors.Is(err, port.ErrUnsafeRepo) {
		t.Fatalf("diff with alternates: %v", err)
	}
}

// Nothing is left in the temp folder after a read.
func TestPrivateGitFolderIsRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	_, dir := repo(t)
	var r Reader
	r.Home = t.TempDir()
	if _, err := r.Diff(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Summary(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(tmp, "agents-deck-git-*"))
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
