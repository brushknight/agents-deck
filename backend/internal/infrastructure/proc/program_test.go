package proc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeFile struct{ fs.FileInfo }

func (fakeFile) IsDir() bool { return false }

func fakeFS(files ...string) func(string) (os.FileInfo, error) {
	return func(p string) (os.FileInfo, error) {
		for _, f := range files {
			if f == p {
				return fakeFile{}, nil
			}
		}
		return nil, fs.ErrNotExist
	}
}

func fakePath(found string) func(string) (string, error) {
	return func(string) (string, error) {
		if found == "" {
			return "", errors.New("not found")
		}
		return found, nil
	}
}

// B3: NixOS has no /bin/ps; ps lives on PATH (or in the system profile).
func TestFindProgram(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string
		path  string
		want  string
	}{
		{"macOS: the system's own ps, not one earlier on PATH", []string{"/bin/ps"}, "/opt/tools/bin/ps", "/bin/ps"},
		{"Linux with procps in /usr/bin", []string{"/usr/bin/ps"}, "", "/usr/bin/ps"},
		{"NixOS: from PATH", nil, "/run/current-system/sw/bin/ps", "/run/current-system/sw/bin/ps"},
		{"NixOS with a bare PATH: the system profile", []string{"/run/current-system/sw/bin/ps"}, "", "/run/current-system/sw/bin/ps"},
		{"nowhere: the bare name, so the error says so", nil, "", "ps"},
	} {
		if got := findProgram("ps", fakePath(c.path), fakeFS(c.files...)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := findProgram("lsof", fakePath(""), fakeFS("/usr/sbin/lsof")); got != "/usr/sbin/lsof" {
		t.Errorf("lsof on macOS: got %q", got)
	}
}

// TestPSRunsFromPATH runs ps with a PATH that holds only a stand-in ps, with
// the system directories hidden: PS() finds it and TopUsers reads it.
func TestPSRunsFromPATH(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "ps")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho '  4242     1 ??         50.0 /opt/tools/busy'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := systemDirs
	systemDirs = []string{filepath.Join(dir, "none")}
	t.Cleanup(func() { systemDirs = saved })
	t.Setenv("PATH", dir)
	if got := PS(); got != fake {
		t.Fatalf("PS() = %q, want %q", got, fake)
	}
	out, err := Output(5*time.Second, PS(), "-ax")
	if err != nil || !strings.Contains(string(out), "busy") {
		t.Fatalf("ran %q: %q, %v", PS(), out, err)
	}
}

// TestNoFixedToolPaths: no code but macOS-only code runs a program from a
// fixed path, which fails on systems that keep it elsewhere (NixOS).
func TestNoFixedToolPaths(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fixed := regexp.MustCompile(`Output\([^,]+,\s*"/`)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_darwin.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range fixed.FindAllString(string(b), -1) {
			t.Errorf("%s runs a program from a fixed path (%s...): use proc.Program", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
