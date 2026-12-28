package proc

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The opener is never really run here: runOpener records what would run.
func fakeOpener(t *testing.T) *[][]string {
	t.Helper()
	var calls [][]string
	old := runOpener
	runOpener = func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}
	t.Cleanup(func() { runOpener = old })
	return &calls
}

func TestOpenWebOpensOnlyWebPages(t *testing.T) {
	calls := fakeOpener(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "setup.command")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"file://" + script, "FILE://" + script, script, "setup.command", "-R", "https://", "javascript:alert(1)", "vscode://file/x", ""} {
		if err := OpenWeb(bad); err == nil {
			t.Errorf("OpenWeb(%q) opened it", bad)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("the opener ran for a refused link: %q", *calls)
	}
	if err := OpenWeb("https://example.com/a?b=1"); err != nil {
		t.Fatal(err)
	}
	got := (*calls)[0]
	if got[len(got)-1] != "https://example.com/a?b=1" {
		t.Fatalf("opened %q", got)
	}
	if runtime.GOOS == "darwin" && (len(got) != 3 || got[0] != "/usr/bin/open" || got[1] != "--") {
		t.Fatalf("macOS: want /usr/bin/open -- <url>, got %q", got)
	}
}

func TestRevealShowsAndNeverOpens(t *testing.T) {
	calls := fakeOpener(t)
	if err := Reveal("docs/setup.command"); err == nil || len(*calls) != 0 {
		t.Fatalf("a relative path was handed over: %v %q", err, *calls)
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "Viewer.app")
	if err := Reveal(app); err != nil {
		t.Fatal(err)
	}
	got := (*calls)[0]
	switch runtime.GOOS {
	case "darwin":
		if len(got) != 4 || got[0] != "/usr/bin/open" || got[1] != "-R" || got[2] != "--" || got[3] != app {
			t.Fatalf("macOS: want /usr/bin/open -R -- <path>, got %q", got)
		}
	case "windows":
		if got[0] != "explorer.exe" || got[1] != "/select,"+app {
			t.Fatalf("windows: got %q", got)
		}
	default:
		if got[0] != "xdg-open" || got[1] != dir {
			t.Fatalf("xdg-open gets the folder, not the file: %q", got)
		}
	}
}

func TestOpenRefusesAnOption(t *testing.T) {
	calls := fakeOpener(t)
	if err := Open("-a"); err == nil || len(*calls) != 0 {
		t.Fatalf("Open(-a): %v %q", err, *calls)
	}
}

// Linux (S-01 recheck): the file manager gets the file's folder only when it
// is a real folder. A link one level below a program
// (file:///repo/tool.jar/readme.md) makes the program the "folder"; it is
// refused, and so is a symlink, to a file or to a folder.
func TestRevealFolderMustBeARealFolder(t *testing.T) {
	repo := t.TempDir()
	for _, name := range []string{"tool.jar", "viewer.desktop", "setup.AppImage", "setup.exe", "run.sh"} {
		prog := filepath.Join(repo, name)
		if err := os.WriteFile(prog, []byte("made-up program\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if dir, err := folderOf(filepath.Join(prog, "readme.md"), os.Lstat); err == nil {
			t.Errorf("%s: the file manager would get %q", name, dir)
		}
	}
	if err := os.Symlink(filepath.Join(repo, "run.sh"), filepath.Join(repo, "to-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "docs"), filepath.Join(repo, "to-folder")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"to-file/x.md", "to-folder/x.md", "missing/x.md"} {
		if dir, err := folderOf(filepath.Join(repo, p), os.Lstat); err == nil {
			t.Errorf("%s: the file manager would get %q", p, dir)
		}
	}
	if dir, err := folderOf(filepath.Join(repo, "docs", "x.md"), os.Lstat); err != nil || dir != filepath.Join(repo, "docs") {
		t.Errorf("a real folder: %q %v", dir, err)
	}
}

// fakeInfo is a file's kind, for a fake Lstat.
type fakeInfo struct{ mode fs.FileMode }

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

// Windows (S-01 recheck): Explorer gets only a drive-letter path whose
// folder is a real local folder. A share (file:////192.0.2.7/share/x) would
// make Windows sign in to that host; a quote or a comma splits Explorer's
// command line. Checked with a made-up disk, so it runs on any computer.
func TestRevealWindowsPathChecks(t *testing.T) {
	disk := map[string]fs.FileMode{
		`C:\`:              fs.ModeDir,
		`C:\repo`:          fs.ModeDir,
		`C:\repo\docs`:     fs.ModeDir,
		`C:\repo\tool.jar`: 0o644,
		`C:\repo\link`:     fs.ModeSymlink,
		`C:\repo\a b`:      fs.ModeDir,
	}
	lstat := func(p string) (fs.FileInfo, error) {
		if m, ok := disk[p]; ok {
			return fakeInfo{m}, nil
		}
		return nil, fs.ErrNotExist
	}
	for _, bad := range []string{
		`\\192.0.2.7\share\x.md`, `\\?\C:\repo\x.md`, `\\.\C:\repo\x.md`, `\192.0.2.7\share\x.md`,
		`C:repo\x.md`, `C:\repo\tool.jar\readme.md`, `C:\repo\link\x.md`, `C:\missing\x.md`,
		`C:\repo\x.md=tool.jar`, `C:\repo\x=\repo\tool.jar`, "C:\\repo\\x.md\ntool.jar", "C:\\repo\\x.md\ttool.jar", "C:\\repo\\x\x1b.md",
		`C:\repo\a"b\x.md`, `C:\repo\a,b\x.md`, `C:\repo\x.md:stream`, `C:/repo/x.md`, "C:\\repo\\x\x00.md", `1:\x`,
	} {
		if arg, err := windowsSelect(bad, lstat); err == nil {
			t.Errorf("%q: Explorer would get %q", bad, arg)
		}
	}
	for path, want := range map[string]string{
		`C:\repo\docs\x.md`: `/select,C:\repo\docs\x.md`,
		`C:\repo\a b\x.md`:  `/select,C:\repo\a b\x.md`,
		`c:\repo\x.md`:      ``, // c:\repo isn't on the made-up disk (it's case sensitive)
		`C:\x.md`:           `/select,C:\x.md`,
		`C:\repo\x.md root`: `/select,C:\repo\x.md root`, // Go quotes it as one argument (to check on Windows)
		`C:\repo\%COMSPEC%`: `/select,C:\repo\%COMSPEC%`, // no shell, so nothing expands it
	} {
		arg, err := windowsSelect(path, lstat)
		if want == "" {
			if err == nil {
				t.Errorf("%q: %q", path, arg)
			}
			continue
		}
		if err != nil || arg != want {
			t.Errorf("%q: %q %v, want %q", path, arg, err, want)
		}
	}
}
