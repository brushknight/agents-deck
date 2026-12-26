package machine

import (
	"fmt"
	"testing"
)

// The colours are the same whatever order the names come in, and eight
// machines get eight colours.
func TestColorsOf(t *testing.T) {
	a := ColorsOf([]string{"mac", "home-1"})
	b := ColorsOf([]string{"home-1", "mac", "mac"})
	if len(a) != 2 || a["mac"] != b["mac"] || a["home-1"] != b["home-1"] {
		t.Fatalf("colours depend on the order: %v, %v", a, b)
	}
	if a["mac"] != 1 || a["home-1"] != 0 {
		t.Errorf("mac and home-1 got %v, want mac 1 (yellow) and home-1 0 (teal)", a)
	}
	var names []string
	for i := range Colors {
		names = append(names, fmt.Sprintf("machine-%d", i))
	}
	seen := map[int]bool{}
	for n, c := range ColorsOf(names) {
		if c < 0 || c >= Colors {
			t.Errorf("%s: colour %d out of range", n, c)
		}
		seen[c] = true
	}
	if len(seen) != Colors {
		t.Errorf("eight machines got %d colours", len(seen))
	}
	if len(ColorsOf(nil)) != 0 {
		t.Error("no machines, some colours")
	}
}
