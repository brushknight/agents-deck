package results

import (
	"strings"
	"testing"
)

// The one cleaner drops every direction override, embedding, isolate and
// hidden character, as well as control characters; the zero-width joiner
// and non-joiner stay (emoji and some scripts need them).
func TestShownDropsDirectionAndHiddenCharacters(t *testing.T) {
	var drop []rune
	for r := rune(0x202a); r <= 0x202e; r++ {
		drop = append(drop, r)
	}
	for r := rune(0x2066); r <= 0x2069; r++ {
		drop = append(drop, r)
	}
	drop = append(drop, 0x200b, 0x200e, 0x200f, 0x2028, 0x2029, 0x2060, 0xfeff, 0x061c, 0x00ad, 0xe0041, 0x1b, 0x07, 0x7f, 0x9b)
	for _, r := range drop {
		in := "a" + string(r) + "b"
		for _, lines := range []bool{false, true} {
			if got := Shown(in, 0, lines); got != "ab" {
				t.Errorf("Shown(%U, lines %v) = %q, want \"ab\"", r, lines, got)
			}
		}
	}
	for _, r := range []rune{0x200c, 0x200d, 0xfe0f} {
		in := "a" + string(r) + "b"
		if got := Shown(in, 0, false); got != in {
			t.Errorf("Shown(%U) = %q: it should stay", r, got)
		}
	}
	if got := Shown("one\ntwo\tthree", 0, true); got != "one\ntwo\tthree" {
		t.Errorf("keepLines: %q", got)
	}
	if got := Shown("one\ntwo", 0, false); got != "onetwo" {
		t.Errorf("one line: %q", got)
	}
	if got := Shown("review‮txt.exe", 0, false); strings.ContainsRune(got, 0x202e) || got != "reviewtxt.exe" {
		t.Errorf("override: %q", got)
	}
	if got := Shown("ééé", 5, false); got != "éé" {
		t.Errorf("cut: %q", got)
	}
}
