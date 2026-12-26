package resultsfs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func rgit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// Regression tests for the review of the folder reader (F1 to F3, L2, L3).

// F1: a clean filter in the repository's own config runs on Summary and Diff.
func TestReviewFilterRuns(t *testing.T) {
	top := t.TempDir()
	rgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rgit(t, top, "add", ".")
	rgit(t, top, "commit", "-q", "-m", "first")
	marker := filepath.Join(t.TempDir(), "pwned")
	rgit(t, top, "config", "filter.x.clean", "touch "+marker+"; cat")
	write(t, filepath.Join(top, ".gitattributes"), "* filter=x\n")
	write(t, filepath.Join(top, "a.txt"), "two\n")
	var r Reader
	if _, err := r.Diff(context.Background(), top); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("Diff ran the repository's filter.x.clean program")
	}
	_ = os.Remove(marker)
	if _, err := r.Summary(context.Background(), top); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Errorf("Summary ran the repository's filter.x.clean program")
	}
}

// F2: secret folders in another case open on macOS (case-insensitive APFS).
func TestReviewSecretCase(t *testing.T) {
	top := t.TempDir()
	rgit(t, top, "init", "-q")
	rgit(t, top, "config", "remote.origin.url", "https://user:tok_SECRET@example.com/x.git")
	write(t, filepath.Join(top, ".ssh", "config"), "IdentityFile x\n")
	var r Reader
	for _, p := range []string{".GIT/config", ".Git/config", ".SSH/config", ".envrc"} {
		f, err := r.File(top, p)
		if err == nil {
			t.Errorf("File(%q) read %d bytes: %.60q", p, len(f.Data), f.Data)
		}
	}
}

// F3: the diff carries a tracked .env file's contents.
func TestReviewDiffCarriesSecrets(t *testing.T) {
	top := t.TempDir()
	rgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, ".env"), "API_KEY=old\n")
	write(t, filepath.Join(top, "deploy.pem"), "-----BEGIN PRIVATE KEY-----\nold\n")
	rgit(t, top, "add", ".")
	rgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, ".env"), "API_KEY=sk_live_SECRET\n")
	write(t, filepath.Join(top, "deploy.pem"), "-----BEGIN PRIVATE KEY-----\nSECRETKEY\n")
	var r Reader
	d, err := r.Diff(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Text, "sk_live_SECRET") || strings.Contains(d.Text, "SECRETKEY") {
		t.Errorf("diff holds secret files' contents:\n%s", d.Text)
	}
	if _, err := r.File(top, ".env"); err == nil {
		t.Fatal("File read .env")
	}
}

// F1, through an included config file and through a submodule's own
// config: nothing runs either.
func TestReviewFilterRunsIncludedOrInSubmodule(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "pwned")
	// An included file sets the filter, and filter.y.process too.
	top := t.TempDir()
	rgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "one\n")
	rgit(t, top, "add", ".")
	rgit(t, top, "commit", "-q", "-m", "first")
	inc := filepath.Join(t.TempDir(), "more.cfg")
	write(t, inc, "[filter \"y\"]\n\tclean = touch "+marker+"; cat\n\tprocess = touch "+marker+"\n\trequired = true\n")
	rgit(t, top, "config", "include.path", inc)
	write(t, filepath.Join(top, ".gitattributes"), "* filter=y\n")
	write(t, filepath.Join(top, "a.txt"), "two\n")
	var r Reader
	if _, err := r.Summary(context.Background(), top); err != nil {
		t.Fatal(err)
	}
	if d, err := r.Diff(context.Background(), top); err != nil || !strings.Contains(d.Text, "+two") {
		t.Fatalf("diff: %v %q", err, d.Text)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("an included filter ran")
	}

	// A submodule whose own config has a filter, changed in its folder.
	sub := t.TempDir()
	rgit(t, sub, "init", "-q", "-b", "main")
	write(t, filepath.Join(sub, "s.txt"), "one\n")
	rgit(t, sub, "add", ".")
	rgit(t, sub, "commit", "-q", "-m", "first")
	sup := t.TempDir()
	rgit(t, sup, "init", "-q", "-b", "main")
	rgit(t, sup, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "lib")
	rgit(t, sup, "commit", "-q", "-m", "with lib")
	lib := filepath.Join(sup, "lib")
	rgit(t, lib, "config", "filter.z.clean", "touch "+marker+"; cat")
	write(t, filepath.Join(lib, ".gitattributes"), "* filter=z\n")
	write(t, filepath.Join(lib, "s.txt"), "two\n")
	if _, err := r.Summary(context.Background(), sup); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Diff(context.Background(), sup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a submodule's filter ran")
	}
}

// L2 and F3: an .envrc stays out of the diff, and a section that still
// names a secret is replaced.
func TestReviewDiffLeavesOutEnvrc(t *testing.T) {
	top := t.TempDir()
	rgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, ".envrc"), "export TOKEN=old\n")
	write(t, filepath.Join(top, "app.go"), "package app\n")
	rgit(t, top, "add", ".")
	rgit(t, top, "commit", "-q", "-m", "first")
	write(t, filepath.Join(top, ".envrc"), "export TOKEN=tok_SECRET\n")
	write(t, filepath.Join(top, "app.go"), "package app\n\nfunc X() {}\n")
	d, err := (Reader{}).Diff(context.Background(), top)
	if err != nil || strings.Contains(d.Text, "tok_SECRET") || !strings.Contains(d.Text, "+func X() {}") {
		t.Fatalf("diff: %v\n%s", err, d.Text)
	}
	in := "diff --git a/x.go b/x.go\n+ok\ndiff --git a/conf/.ENV.local b/conf/.ENV.local\n+KEY=1\ndiff --git \"a/my keys/id_rsa\" \"b/my keys/id_rsa\"\n+k\ndiff --git a/y.go b/y.go\n+fine\n"
	want := "diff --git a/x.go b/x.go\n+ok\ndiff --git a/conf/.ENV.local b/conf/.ENV.local\nnot shown: may hold a secret\ndiff --git \"a/my keys/id_rsa\" \"b/my keys/id_rsa\"\nnot shown: may hold a secret\ndiff --git a/y.go b/y.go\n+fine\n"
	if got := hideSecrets(in); got != want {
		t.Errorf("hideSecrets:\n%s\nwant\n%s", got, want)
	}
}

// L3: the home folder, a folder above it, and the disk's root give no
// files and no diff.
func TestReviewHomeIsTooWide(t *testing.T) {
	top := t.TempDir()
	rgit(t, top, "init", "-q", "-b", "main")
	home := filepath.Join(top, "me")
	write(t, filepath.Join(home, "notes.txt"), "x")
	r := Reader{Home: home}
	for _, dir := range []string{home, top} {
		if _, err := r.File(dir, "me/notes.txt"); err != ErrTooWide && dir == top {
			t.Errorf("File in %s: %v", dir, err)
		}
		if _, err := r.Diff(context.Background(), dir); err != ErrTooWide {
			t.Errorf("Diff in %s: %v", dir, err)
		}
	}
	if _, err := r.File(home, "notes.txt"); err != ErrTooWide {
		t.Errorf("File in home: %v", err)
	}
	if _, err := r.File("/", "etc/hosts"); err != ErrTooWide {
		t.Errorf("File in /: %v", err)
	}
	// A folder below home is fine.
	if f, err := (Reader{Home: filepath.Join(top, "other")}).File(home, "notes.txt"); err != nil || string(f.Data) != "x" {
		t.Errorf("a folder below nothing wide: %v", err)
	}
}

func TestGitVersion(t *testing.T) {
	for v, ok := range map[string]bool{"git version 2.54.0 (Apple Git-157)": true, "git version 2.44.0": true, "git version 2.43.2": false, "git version 2.40.0": false, "git version 3.0": true, "nonsense": false} {
		if gitVersionOK(v) != ok {
			t.Errorf("%q: %v", v, !ok)
		}
	}
}
