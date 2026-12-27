package resultsfs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// repo is a git repository in a temp folder with one commit, and the
// agent's folder web/ inside it; it is skipped without git.
func repo(t *testing.T) (top, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	top = t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", top, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "fix-login")
	dir = filepath.Join(top, "web")
	write(t, filepath.Join(dir, "app.go"), "package app\n")
	write(t, filepath.Join(dir, "old.txt"), "old\n")
	write(t, filepath.Join(top, "README.md"), "top\n")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	write(t, filepath.Join(dir, "app.go"), "package app\n\nfunc Login() {}\n")
	_ = os.Remove(filepath.Join(dir, "old.txt"))
	write(t, filepath.Join(dir, "report.html"), "<p>done</p>")
	write(t, filepath.Join(top, "README.md"), "outside the agent's folder\n")
	return top, dir
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSummaryAndDiff(t *testing.T) {
	_, dir := repo(t)
	var r Reader
	s, err := r.Summary(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Git || s.Branch != "fix-login" || s.Head == "" {
		t.Fatalf("summary: %+v", s)
	}
	got := map[string]string{}
	for _, c := range s.Changed {
		got[c.Path] = c.Status
	}
	want := map[string]string{"app.go": "modified", "old.txt": "deleted", "report.html": "untracked"}
	if len(got) != len(want) {
		t.Fatalf("changed: %v, want %v (README.md is outside the folder)", got, want)
	}
	for p, st := range want {
		if got[p] != st {
			t.Errorf("%s: %q, want %q", p, got[p], st)
		}
	}
	d, err := r.Diff(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Text, "+func Login() {}") || !strings.Contains(d.Text, "a/app.go") || strings.Contains(d.Text, "README") || d.Cut {
		t.Errorf("diff:\n%s", d.Text)
	}
}

// On a system where a backslash is part of a name, a file named with one
// is listed and diffed like any other (it used to make the whole read fail
// as "outside the folder").
func TestNameWithBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a backslash divides a path on Windows")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	top := t.TempDir()
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a\\b.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, "a\\b.txt"), "two\n")
	r := Reader{Home: t.TempDir()}
	s, err := r.Summary(context.Background(), top)
	if err != nil || len(s.Changed) != 1 || s.Changed[0].Path != "a\\b.txt" {
		t.Fatalf("summary: %+v %v", s.Changed, err)
	}
	d, err := r.Diff(context.Background(), top)
	if err != nil || !strings.Contains(d.Text, "+two") {
		t.Fatalf("diff: %v\n%s", err, d.Text)
	}
}

func TestNotARepository(t *testing.T) {
	dir := t.TempDir()
	var r Reader
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	s, err := r.Summary(context.Background(), dir)
	if err != nil || s.Git || len(s.Changed) != 0 {
		t.Errorf("summary outside git: %+v %v", s, err)
	}
	if _, err := r.Diff(context.Background(), dir); err == nil {
		t.Error("a diff outside git")
	}
	if _, err := r.Summary(context.Background(), filepath.Join(dir, "gone")); err != ErrNoFolder {
		t.Errorf("a folder that isn't there: %v", err)
	}
}

func TestFileStaysInsideTheFolder(t *testing.T) {
	top, dir := repo(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.txt"), "not yours")
	write(t, filepath.Join(dir, ".env"), "TOKEN=1")
	links := map[string]string{
		"out.txt":     filepath.Join(outside, "secret.txt"), // out of the folder
		"up.md":       filepath.Join(top, "README.md"),      // out of the folder, into the repo
		"settings.md": filepath.Join(dir, ".env"),           // inside, to a secret
		"ok.html":     filepath.Join(dir, "report.html"),    // inside
	}
	for name, to := range links {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Skip("no symlinks here")
		}
	}
	var r Reader
	f, err := r.File(dir, "report.html")
	if err != nil || string(f.Data) != "<p>done</p>" || f.Size != 11 || f.Path != "report.html" {
		t.Fatalf("report.html: %+v %v", f, err)
	}
	if f, err := r.File(dir, "ok.html"); err != nil || string(f.Data) != "<p>done</p>" {
		t.Errorf("a link inside the folder: %v", err)
	}
	for rel, want := range map[string]error{
		"out.txt": ErrNotFile, "up.md": ErrNotFile, "settings.md": results.ErrSecret, ".env": results.ErrSecret,
		"../README.md": results.ErrBadPath, "/etc/hosts": results.ErrBadPath, "missing.txt": ErrNotFile, ".": results.ErrBadPath,
		"sub": ErrNotFile,
	} {
		if rel == "sub" {
			_ = os.Mkdir(filepath.Join(dir, "sub"), 0o755)
		}
		if _, err := r.File(dir, rel); err != want {
			t.Errorf("File(%q): %v, want %v", rel, err, want)
		}
	}
	if err := mkfifo(filepath.Join(dir, "pipe")); err == nil {
		if _, err := r.File(dir, "pipe"); err != ErrNotFile {
			t.Errorf("a pipe: %v", err)
		}
	}
	big := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(big, make([]byte, results.MaxFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.File(dir, "big.bin"); err != ErrTooBig {
		t.Errorf("a file over the cap: %v", err)
	}
}

func TestDiffIsCut(t *testing.T) {
	_, dir := repo(t)
	write(t, filepath.Join(dir, "app.go"), strings.Repeat("x\n", results.MaxDiff))
	d, err := (Reader{}).Diff(context.Background(), dir)
	if err != nil || !d.Cut || len(d.Text) != results.MaxDiff {
		t.Fatalf("diff of %d bytes, cut %v, %v", len(d.Text), d.Cut, err)
	}
}

// mkfifo makes a named pipe with mkfifo(1), where there is one.
func mkfifo(p string) error { return exec.Command("mkfifo", p).Run() }
