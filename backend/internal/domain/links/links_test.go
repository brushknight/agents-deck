package links

import (
	"fmt"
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

// A book in a file opens with filestore.OpenLinks: Open with a path says so
// and gives a book in memory.
func TestOpenWithAPath(t *testing.T) {
	b, err := Open("links.json")
	if err == nil || !strings.Contains(err.Error(), "filestore.OpenLinks") {
		t.Errorf("error: %v", err)
	}
	if ok, err := b.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Errorf("link in memory: %v %v", ok, err)
	}
}

func TestReload(t *testing.T) {
	b := New([]Pair{{"a1", "b1"}}, nil)
	told := 0
	b.OnChange(func() { told++ })
	if err := b.Reload(func() ([]Pair, error) { return []Pair{{"c1", "a1"}, {"a1", "c1"}, {"x", "x"}}, nil }); err != nil {
		t.Fatal(err)
	}
	if got := b.All(); len(got) != 1 || got[0] != (Pair{"a1", "c1"}) || told != 1 {
		t.Fatalf("after Reload: %v, told %d", got, told)
	}
	_ = b.Reload(func() ([]Pair, error) { return []Pair{{"a1", "c1"}}, nil })
	if told != 1 {
		t.Fatal("told for a Reload that changed nothing")
	}
}
