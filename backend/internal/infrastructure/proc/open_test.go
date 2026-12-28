package proc

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
