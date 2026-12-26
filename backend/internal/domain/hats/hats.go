// Package hats holds the hat rules: every agent wears a pixel hat picked by
// its working folder, so agents of one project look alike on the deck. A
// stable hash of the folder picks the shape and the colour; a hat set by
// hand for a folder (config.json "hats") overrides it. Where the hats set by
// hand are kept is not this package's business: infrastructure/hats keeps
// them in config.json.
package hats

import (
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Shapes, in hash order (adding one reshuffles automatic hats, so append only).
var Shapes = []string{"hard hat", "cap", "beanie", "helmet", "wizard", "beret", "chef",
	"crown", "headphones", "propeller", "top hat", "cowboy", "bandana"}

// Colors: never the status orange.
var Colors = []string{"teal", "blue", "yellow", "green", "purple", "pink", "sky", "ink"}

// None is the shape for "no hat".
const None = "none"

// ErrNoFolder is a hat set for no folder.
var ErrNoFolder = errors.New("no folder")

// Auto picks the hat for a working folder: shape and colour from one stable
// hash (FNV-1a 32), so the same folder always wears the same hat.
func Auto(folder string) model.Hat {
	h := fnv.New32a()
	_, _ = h.Write([]byte(Clean(folder)))
	v := h.Sum32()
	return model.Hat{Shape: Shapes[v%uint32(len(Shapes))], Color: Colors[(v>>8)%uint32(len(Colors))], Auto: true}
}

// Clean normalizes a folder key (absolute, no trailing slash).
func Clean(folder string) string {
	if folder == "" {
		return ""
	}
	return filepath.Clean(folder)
}

// Override is a manual choice for one folder.
type Override struct {
	Shape string `json:"shape"`
	Color string `json:"color,omitempty"`
}

// Validate checks a shape and colour; an empty colour keeps the automatic one.
func Validate(shape, color string) error {
	if shape != None && !contains(Shapes, shape) {
		return fmt.Errorf("unknown hat %q (one of: %s, none)", shape, strings.Join(Shapes, ", "))
	}
	if color != "" && !contains(Colors, color) {
		return fmt.Errorf("unknown colour %q (one of: %s)", color, strings.Join(Colors, ", "))
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// For is the hat an agent working in folder wears, given the hats set by
// hand by clean folder (nil: no hat).
func For(folder string, over map[string]Override) *model.Hat {
	if folder == "" {
		return nil
	}
	folder = Clean(folder)
	hat := Auto(folder)
	if o, ok := over[folder]; ok {
		if o.Shape == None {
			return nil
		}
		hat.Shape, hat.Auto = o.Shape, false
		if o.Color != "" {
			hat.Color = o.Color
		}
	}
	return &hat
}

// Keep is the hats set by hand that count, as read from where they are
// kept: the valid ones, by clean folder. It is never nil.
//
// Two keys can name one folder ("/a/b" and "/a/b/", from a hand-edited
// file). Then the key already clean wins, as that is the one a set writes;
// among the others the first in sorted order does. So a folder always wears
// the same hat, whichever order the keys were read in.
func Keep(read map[string]Override) map[string]Override {
	out := map[string]Override{}
	from := map[string]string{} // clean folder -> the key its hat came from
	for k, v := range read {
		if Validate(v.Shape, v.Color) != nil {
			continue
		}
		c := Clean(k)
		if prev, ok := from[c]; ok && !wins(k, prev, c) {
			continue
		}
		out[c], from[c] = v, k
	}
	return out
}

// wins says whether key k beats key prev, both naming the clean folder c.
func wins(k, prev, c string) bool {
	if (k == c) != (prev == c) {
		return k == c
	}
	return k < prev
}

// CheckSet says what is wrong with setting a hat for folder (auto: back to
// the automatic one), if anything.
func CheckSet(folder, shape, color string, auto bool) error {
	if Clean(folder) == "" {
		return ErrNoFolder
	}
	if !auto {
		return Validate(shape, color)
	}
	return nil
}

// Set is all with the hat for folder set (auto: the hand-set one removed),
// under its clean key only: other keys that name the same folder go. It
// changes all and returns it; a nil all starts empty.
func Set(all map[string]Override, folder, shape, color string, auto bool) map[string]Override {
	if all == nil {
		all = map[string]Override{}
	}
	folder = Clean(folder)
	for k := range all { // every other spelling of the folder goes too
		if k != folder && Clean(k) == folder {
			delete(all, k)
		}
	}
	if auto {
		delete(all, folder)
	} else {
		all[folder] = Override{Shape: shape, Color: color}
	}
	return all
}
