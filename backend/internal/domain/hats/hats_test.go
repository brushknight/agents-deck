package hats

import (
	"errors"
	"testing"
)

// A hat set by hand wins over the automatic one by clean folder; "none" is
// no hat, and a colour left out keeps the automatic one.
func TestForWithHatsSetByHand(t *testing.T) {
	dir := "/made-up/dev/app"
	over := map[string]Override{dir: {Shape: "cowboy"}, "/made-up/dev/plain": {Shape: None}}
	if h := For(dir+"/", over); h == nil || h.Shape != "cowboy" || h.Color != Auto(dir).Color || h.Auto {
		t.Errorf("set by hand: %+v", h)
	}
	if h := For("/made-up/dev/plain", over); h != nil {
		t.Errorf("none: %+v", h)
	}
	if h := For("/made-up/dev/other", over); h == nil || *h != Auto("/made-up/dev/other") {
		t.Errorf("automatic: %+v", h)
	}
	if h := For("", over); h != nil {
		t.Errorf("no folder: %+v", h)
	}
}

// Keep drops hats that break the rules and cleans the folders.
func TestKeep(t *testing.T) {
	got := Keep(map[string]Override{"/a/": {Shape: "cap", Color: "teal"}, "/b": {Shape: "sombrero"}, "/c": {Shape: "cap", Color: "orange"}})
	if len(got) != 1 || got["/a"] != (Override{Shape: "cap", Color: "teal"}) {
		t.Errorf("kept %v", got)
	}
	if Keep(nil) == nil {
		t.Error("nothing read keeps an empty map, not nil")
	}
}

func TestSet(t *testing.T) {
	all := Set(nil, "/a/", "cap", "", false)
	all = Set(all, "/b", "beret", "pink", false)
	if len(all) != 2 || all["/a"] != (Override{Shape: "cap"}) {
		t.Fatalf("set: %v", all)
	}
	if all = Set(all, "/a", "", "", true); len(all) != 1 || all["/b"].Shape != "beret" {
		t.Errorf("back to auto: %v", all)
	}
	if err := CheckSet("", "cap", "", false); !errors.Is(err, ErrNoFolder) || err.Error() != "no folder" {
		t.Errorf("no folder: %v", err)
	}
	if CheckSet("/a", "sombrero", "", false) == nil || CheckSet("/a", "cap", "orange", false) == nil {
		t.Error("unknown shapes and colours are refused")
	}
	if err := CheckSet("/a", "sombrero", "", true); err != nil {
		t.Errorf("auto takes no shape: %v", err)
	}
}
