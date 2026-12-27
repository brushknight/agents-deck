package results

import (
	"strings"
	"testing"
)

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{"a.txt": "a.txt", "./out/r.html": "out/r.html", "dir/": "dir"} {
		if got, err := CleanPath(in); err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "../x", "a/../../x", "a/..", "docs/x/../y.md", ".", "a\x00b", "a\x1b[2Jb", "c:\\x", strings.Repeat("a", MaxPath+1), "a\xffb"} {
		if _, err := CleanPath(bad); err != ErrBadPath {
			t.Errorf("CleanPath(%q): %v, want ErrBadPath", bad, err)
		}
	}
	for _, s := range []string{".env", "web/.env.local", ".git/config", "sub/.git/HEAD", "keys/server.PEM", "id_rsa", "id_ed25519.pub", ".ssh/known_hosts", "a/.aws/credentials", ".netrc", "store.p12"} {
		if _, err := CleanPath(s); err != ErrSecret {
			t.Errorf("CleanPath(%q): %v, want ErrSecret", s, err)
		}
	}
	if _, err := CleanPath("docs/environment.md"); err != nil {
		t.Errorf("a file named like env refused: %v", err)
	}
}

func TestClean(t *testing.T) {
	in := "a\x1b]52;c;aGk=\x07b\x9bc\r\nd\te\x7f\xff" + "é"
	if got := Clean(in, 0, false); got != "a]52;c;aGk=bcdeé" {
		t.Errorf("Clean: %q", got)
	}
	if got := Clean(in, 0, true); got != "a]52;c;aGk=bc\nd\teé" {
		t.Errorf("Clean, lines kept: %q", got)
	}
	if got := Clean("ééé", 5, false); got != "éé" {
		t.Errorf("cut inside a character: %q", got)
	}
}

func TestLinks(t *testing.T) {
	md := "Done: [the report](https://example.com/r/1). Also https://example.com/r/1 and <https://example.org/a?b=c>, " +
		"https://user:pw@example.net/x http://example.com/plain https://" + strings.Repeat("x", MaxLink) + ".com " +
		"https://a.example/1 https://a.example/2 https://a.example/3"
	got := Links(md)
	want := []string{"https://example.com/r/1", "https://example.org/a?b=c", "https://a.example/1", "https://a.example/2"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("Links:\n got %q\nwant %q", got, want)
	}
}

func TestCleanSummary(t *testing.T) {
	s := Summary{Agent: "k1\x1b[31m", Branch: "main\x07", Changed: make([]Change, MaxChanged+3), Links: []string{"javascript:alert(1)", "https://example.com/ok"}}
	s.Changed[0] = Change{Path: "a\x1b[2J.go", Status: "modified"}
	c := CleanSummary(s)
	if c.Agent != "k1[31m" || c.Branch != "main" || len(c.Changed) != MaxChanged || c.More != 3 || c.Changed[0].Path != "a[2J.go" {
		t.Errorf("CleanSummary: %+v", c)
	}
	if len(c.Links) != 1 || c.Links[0] != "https://example.com/ok" {
		t.Errorf("links: %v", c.Links)
	}
}
