package node

import "testing"

// Colours: the same for the same names in any order, distinct up to eight
// machines, and the web, the panel and the boards all draw this one.
func TestColors(t *testing.T) {
	a := Colors([]string{"mac", "home-1"})
	b := Colors([]string{"home-1", "mac", "mac"})
	if len(a) != 2 || a["mac"] != b["mac"] || a["home-1"] != b["home-1"] {
		t.Fatalf("order or repeats changed it: %v %v", a, b)
	}
	// The web's colours before this rule moved here: home-1 teal, mac yellow.
	if a["home-1"] != 0 || a["mac"] != 1 {
		t.Errorf("home-1 %d, mac %d: want 0 and 1", a["home-1"], a["mac"])
	}
	names := []string{"a1", "b2", "c3", "d4", "e5", "f6", "g7", "h8"}
	seen := map[int]bool{}
	for n, c := range Colors(names) {
		if c < 0 || c >= MachineColors || seen[c] {
			t.Errorf("%s: colour %d (taken or out of range)", n, c)
		}
		seen[c] = true
	}
}
