package hats

import (
	"errors"
	"path/filepath"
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

// Two keys for one folder (a hand-edited file) give the same hat every time:
// the clean key, which a set writes, wins; else the first in sorted order.
// Each case runs many times, as map order changes from run to run.
func TestKeepOneKeyPerFolder(t *testing.T) {
	capHat, beret, chef := Override{Shape: "cap"}, Override{Shape: "beret"}, Override{Shape: "chef"}
	sep := string(filepath.Separator)
	web, x, y := Clean("/qa/web"), Clean("/x"), Clean("/y") // clean keys, on Windows too
	webSlash, webDouble := web+sep, Clean("/qa")+sep+sep+"web"
	cases := []struct {
		read map[string]Override
		want map[string]Override
	}{
		// the clean key wins, before and after the other in sorted order
		{map[string]Override{web: capHat, webSlash: beret}, map[string]Override{web: capHat}},
		{map[string]Override{webDouble: beret, web: capHat, webSlash: chef}, map[string]Override{web: capHat}},
		// no clean key: the first in sorted order
		{map[string]Override{x + sep + sep: beret, x + sep: capHat}, map[string]Override{x: capHat}},
		// a clean key that isn't valid doesn't count
		{map[string]Override{y: {Shape: "sombrero"}, y + sep: chef}, map[string]Override{y: chef}},
	}
	for _, c := range cases {
		for range 100 {
			got := Keep(c.read)
			if len(got) != len(c.want) {
				t.Fatalf("Keep(%v) = %v, want %v", c.read, got, c.want)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Fatalf("Keep(%v) = %v, want %v", c.read, got, c.want)
				}
			}
		}
	}
}

// A set leaves one key for its folder: the other spellings of it go, so the
// hat set is the one worn, and back to auto is really the automatic hat.
func TestSetLeavesOneKeyPerFolder(t *testing.T) {
	sep := string(filepath.Separator)
	web, webs := Clean("/qa/web"), Clean("/qa/webs")
	webSlash, webDouble := web+sep, Clean("/qa")+sep+sep+"web"
	read := map[string]Override{webSlash: {Shape: "beret"}, webDouble: {Shape: "chef"}, webs: {Shape: "crown"}}
	all := Set(read, web, "cap", "", false)
	if len(all) != 2 || all[web] != (Override{Shape: "cap"}) || all[webs].Shape != "crown" {
		t.Fatalf("set: %v", all)
	}
	all[webSlash] = Override{Shape: "beret"}
	if all = Set(all, webSlash, "", "", true); len(all) != 1 || all[webs].Shape != "crown" {
		t.Errorf("back to auto: %v", all)
	}
	if h := For(web, Keep(all)); h == nil || !h.Auto {
		t.Errorf("back to auto wears %+v", h)
	}
}
