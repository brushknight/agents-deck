package links

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewPair(t *testing.T) {
	if p, err := NewPair("m7q2xd", "k3f9a2"); err != nil || p != (Pair{"k3f9a2", "m7q2xd"}) {
		t.Errorf("stored once, smaller first: %v %v", p, err)
	}
	if p, _ := NewPair("k3f9a2", "m7q2xd@s"); p.Other("k3f9a2") != "m7q2xd@s" || p.Other("m7q2xd@s") != "k3f9a2" || p.Other("zz") != "" {
		t.Errorf("Other: %v", p)
	}
	if _, err := NewPair("k3f9a2", "k3f9a2"); err != ErrSelf {
		t.Errorf("self link: %v", err)
	}
	for _, bad := range [][2]string{{"", "k3f9a2"}, {"k3f9a2", "Bad Id"}, {"../x", "k3f9a2"}} {
		if _, err := NewPair(bad[0], bad[1]); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.json")
	b, err := Open(path)
	if err != nil || len(b.All()) != 0 {
		t.Fatalf("no file: %v %v", b.All(), err)
	}
	ch, stop := b.Subscribe()
	defer stop()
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
	var f File
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != 1 || len(f.Links) != 3 || f.Links[0] != (Pair{"k3f9a2", "m7q2xd"}) {
		t.Errorf("file:\n%s", raw)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if ok, _ := b.Unlink("p4n8sa", "m7q2xd"); !ok {
		t.Error("unlink")
	}
	if ok, err := b.Unlink("p4n8sa", "m7q2xd"); ok || err != nil {
		t.Errorf("unlink again: %v %v", ok, err)
	}
	// Read back from disk.
	b2, err := Open(path)
	if err != nil || fmt.Sprint(b2.All()) != "[[k3f9a2 m7q2xd] [m7q2xd s1s4dm]]" {
		t.Errorf("reopened: %v %v", b2.All(), err)
	}
	// Removing an agent removes its links.
	if n, err := b.Drop("m7q2xd"); n != 2 || err != nil || len(b.All()) != 0 {
		t.Errorf("drop: %d %v %v", n, err, b.All())
	}
	if n, _ := b.Drop("m7q2xd"); n != 0 {
		t.Errorf("drop again: %d", n)
	}
}

func TestBookFull(t *testing.T) {
	b, _ := Open("")
	for i := range Max {
		if _, err := b.Link("a0", fmt.Sprintf("b%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Link("a0", "c1"); err != ErrFull {
		t.Errorf("past the most: %v", err)
	}
	if ok, err := b.Link("a0", "b7"); ok || err != nil {
		t.Errorf("one there already, when full: %v %v", ok, err)
	}
}

func TestOpenBadFiles(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"junk":    "not json",
		"version": `{"version": 2, "links": []}`,
		"self":    `{"version": 1, "links": [["a1", "a1"]]}`,
		"badid":   `{"version": 1, "links": [["a1", "No Such"]]}`,
		"toomany": `{"version": 1, "links": [` + strings.Repeat(`["a1","b1"],`, Max) + `["a1","b2"]]}`,
	} {
		d := filepath.Join(dir, name)
		os.Mkdir(d, 0o700)
		p := filepath.Join(d, "links.json")
		os.WriteFile(p, []byte(body), 0o600)
		b, err := Open(p)
		if err == nil || len(b.All()) != 0 {
			t.Errorf("%s: %v %v", name, err, b.All())
		}
		// The bad file is kept aside, and a new link doesn't overwrite it.
		if _, err := b.Link("k3f9a2", "m7q2xd"); err != nil {
			t.Fatalf("%s: link: %v", name, err)
		}
		bad, _ := filepath.Glob(p + ".bad-*")
		if len(bad) != 1 {
			t.Fatalf("%s: kept copies %v", name, bad)
		}
		raw, _ := os.ReadFile(bad[0])
		fi, _ := os.Stat(bad[0])
		if string(raw) != body || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: kept copy changed: %q %v", name, raw, fi.Mode())
		}
		if !strings.Contains(err.Error(), filepath.Base(bad[0])) {
			t.Errorf("%s: the error doesn't say where it went: %v", name, err)
		}
	}
	// Repeats (either way round) are kept once.
	p := filepath.Join(dir, "repeats.json")
	os.WriteFile(p, []byte(`{"version": 1, "links": [["b1", "a1"], ["a1", "b1"], ["a1", "c1"]]}`), 0o600)
	if b, err := Open(p); err != nil || fmt.Sprint(b.All()) != "[[a1 b1] [a1 c1]]" {
		t.Errorf("repeats: %v %v", b.All(), err)
	}
}
