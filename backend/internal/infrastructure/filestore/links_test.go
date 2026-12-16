package filestore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
)

func TestLinksFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.json")
	b, err := OpenLinks(path)
	if err != nil || len(b.All()) != 0 {
		t.Fatalf("no file: %v %v", b.All(), err)
	}
	ch := make(chan struct{}, 1)
	b.OnChange(func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	})
	for _, l := range [][2]string{{"m7q2xd", "k3f9a2"}, {"m7q2xd", "p4n8sa"}, {"s1s4dm", "m7q2xd"}} {
		if ok, err := b.Link(l[0], l[1]); !ok || err != nil {
			t.Fatalf("link %v: %v %v", l, ok, err)
		}
	}
	select {
	case <-ch:
	default:
		t.Error("no change told")
	}
	if ok, err := b.Link("k3f9a2", "m7q2xd"); ok || err != nil {
		t.Errorf("the same link the other way round: %v %v", ok, err)
	}
	if got := fmt.Sprint(b.Of("m7q2xd")); got != "[k3f9a2 p4n8sa s1s4dm]" {
		t.Errorf("Of: %s", got)
	}
	raw, _ := os.ReadFile(path)
	var f links.File
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != 1 || len(f.Links) != 3 || f.Links[0] != (links.Pair{"k3f9a2", "m7q2xd"}) {
		t.Errorf("file:\n%s", raw)
	}
	if fi, _ := os.Stat(path); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if ok, _ := b.Unlink("p4n8sa", "m7q2xd"); !ok {
		t.Error("unlink")
	}
	if ok, err := b.Unlink("p4n8sa", "m7q2xd"); ok || err != nil {
		t.Errorf("unlink again: %v %v", ok, err)
	}
	// Read back from disk.
	b2, err := OpenLinks(path)
	if err != nil || fmt.Sprint(b2.All()) != "[[k3f9a2 m7q2xd] [m7q2xd s1s4dm]]" {
		t.Errorf("reopened: %v %v", b2.All(), err)
	}
	// A book read from the file saves to it too.
	if ok, err := b2.Link("p4n8sa", "s1s4dm"); !ok || err != nil {
		t.Fatalf("link on the reopened book: %v %v", ok, err)
	}
	if b3, _ := OpenLinks(path); fmt.Sprint(b3.All()) != "[[k3f9a2 m7q2xd] [m7q2xd s1s4dm] [p4n8sa s1s4dm]]" {
		t.Errorf("the reopened book's link wasn't saved: %v", b3.All())
	}
	// Removing an agent removes its links.
	if n, err := b.Drop("m7q2xd"); n != 2 || err != nil || len(b.All()) != 0 {
		t.Errorf("drop: %d %v %v", n, err, b.All())
	}
	if n, _ := b.Drop("m7q2xd"); n != 0 {
		t.Errorf("drop again: %d", n)
	}
}

func TestLinksBadFiles(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"junk":    "not json",
		"version": `{"version": 2, "links": []}`,
		"self":    `{"version": 1, "links": [["a1", "a1"]]}`,
		"badid":   `{"version": 1, "links": [["a1", "No Such"]]}`,
		"toomany": `{"version": 1, "links": [` + strings.Repeat(`["a1","b1"],`, links.Max) + `["a1","b2"]]}`,
	} {
		d := filepath.Join(dir, name)
		os.Mkdir(d, 0o700)
		p := filepath.Join(d, "links.json")
		os.WriteFile(p, []byte(body), 0o600)
		b, err := OpenLinks(p)
		if err == nil || len(b.All()) != 0 {
			t.Errorf("%s: %v %v", name, err, b.All())
		}
		// The bad file is kept aside, and a new link doesn't overwrite it.
		if _, err := b.Link("k3f9a2", "m7q2xd"); err != nil {
			t.Fatalf("%s: link: %v", name, err)
		}
		// The book after a bad file saves to the same file.
		if got, err := OpenLinks(p); err != nil || fmt.Sprint(got.All()) != "[[k3f9a2 m7q2xd]]" {
			t.Errorf("%s: the link wasn't saved: %v %v", name, got.All(), err)
		}
		bad, _ := filepath.Glob(p + ".bad-*")
		if len(bad) != 1 {
			t.Fatalf("%s: kept copies %v", name, bad)
		}
		raw, _ := os.ReadFile(bad[0])
		fi, _ := os.Stat(bad[0])
		if string(raw) != body || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: kept copy changed: %q %v", name, raw, fi.Mode())
		}
		if !strings.Contains(err.Error(), filepath.Base(bad[0])) {
			t.Errorf("%s: the error doesn't say where it went: %v", name, err)
		}
	}
	// Repeats (either way round) are kept once.
	p := filepath.Join(dir, "repeats.json")
	os.WriteFile(p, []byte(`{"version": 1, "links": [["b1", "a1"], ["a1", "b1"], ["a1", "c1"]]}`), 0o600)
	if b, err := OpenLinks(p); err != nil || fmt.Sprint(b.All()) != "[[a1 b1] [a1 c1]]" {
		t.Errorf("repeats: %v %v", b.All(), err)
	}
}

// A book with no file is a mistake: it says so, and keeps its links in memory.
func TestLinksNoPath(t *testing.T) {
	b, err := OpenLinks("")
	if err == nil {
		t.Error("no error")
	}
	if ok, err := b.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Errorf("link in memory: %v %v", ok, err)
	}
}
