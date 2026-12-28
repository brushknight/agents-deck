package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkTarget(t *testing.T) {
	for _, c := range []struct {
		link, word string
		want       clickTarget
	}{
		{"https://example.com/a?b=1", "", clickTarget{Web: "https://example.com/a?b=1"}},
		{"file:///Users/sam/dev/app/main.go", "", clickTarget{File: filepath.FromSlash("/Users/sam/dev/app/main.go")}},
		{"file://localhost/Users/sam/x.md", "", clickTarget{File: filepath.FromSlash("/Users/sam/x.md")}},
		{"", "(https://example.com/docs).", clickTarget{Web: "https://example.com/docs"}},
		{"", `"http://localhost:7340/x",`, clickTarget{Web: "http://localhost:7340/x"}},
		{"", "hello", clickTarget{}},
		{"", "src/auth/session.ts", clickTarget{}},
		{"", "", clickTarget{}},
		{"javascript:alert(1)", "", clickTarget{}},
		{"vscode://file/x", "", clickTarget{}},
		{"https://", "", clickTarget{}},
		{"", "ftp://example.com", clickTarget{}},
		{"https://example.com/a b", "", clickTarget{}},
		{"file://192.0.2.7/share/x.command", "", clickTarget{}}, // another computer's file
		{"file:docs/setup.command", "", clickTarget{}},          // not a full path
	} {
		if got := linkTarget(c.link, c.word); got != c.want {
			t.Errorf("linkTarget(%q, %q) = %+v, want %+v", c.link, c.word, got, c.want)
		}
	}
}

// S-01: one plain click in an agent's pane runs `agentctl open-link` with the
// link under the mouse, and the agent's output decides that link. A file:
// link to a program (a .command Terminal runs, an .app bundle, a symlink to
// one, a Terminal settings file) must never reach the opener: it is only
// shown in the file manager. Nothing is really opened here: both actions
// are recorded.
func TestClickOnAFileLinkNeverOpensIt(t *testing.T) {
	repo := t.TempDir() // stands for a cloned repository an agent works in
	script := filepath.Join(repo, "docs", "setup.command")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho made-up payload\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(repo, "tools", "Viewer.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, "readme-link")
	if err := os.Symlink(script, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ link, word, file string }{
		{"file://" + filepath.ToSlash(script), "", script},
		{"FILE://" + filepath.ToSlash(script), "", script},
		{"file://" + filepath.ToSlash(app), "", app},
		{"file://" + filepath.ToSlash(link), "", link},
		{"file://" + filepath.ToSlash(repo) + "/x.terminal", "", filepath.Join(repo, "x.terminal")},
		{"file://" + filepath.ToSlash(repo) + "/../" + filepath.Base(repo) + "/docs/setup.command", "", script},
		{"", "(file://" + filepath.ToSlash(script) + ").", script}, // a bare word in the output
	} {
		var opened, shown []string
		err := clickLink(linkTarget(c.link, c.word),
			func(u string) error { opened = append(opened, u); return nil },
			func(p string) error { shown = append(shown, p); return nil })
		if err != nil {
			t.Fatal(err)
		}
		if len(opened) != 0 {
			t.Errorf("%s %s: handed to the opener: %q", c.link, c.word, opened)
		}
		if len(shown) != 1 || shown[0] != c.file {
			t.Errorf("%s %s: shown %q, want only %q", c.link, c.word, shown, c.file)
		}
	}
}

func TestClickOnAWebLinkOpensIt(t *testing.T) {
	var opened, shown []string
	_ = clickLink(linkTarget("https://example.com/docs", ""),
		func(u string) error { opened = append(opened, u); return nil },
		func(p string) error { shown = append(shown, p); return nil })
	if len(opened) != 1 || opened[0] != "https://example.com/docs" || len(shown) != 0 {
		t.Fatalf("opened %q, shown %q", opened, shown)
	}
}
