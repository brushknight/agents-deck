package machine

import (
	"hash/fnv"
	"sort"
)

// Colors is how many colours machines take turns in. A screen draws colour
// c as entry c of its palette, in this order (docs/protocol.md, Machines):
// teal, yellow, blue, pink, green, brown, purple, red.
const Colors = 8

// ColorsOf gives each machine of a workspace its colour, 0 to Colors-1:
// going through the names in order, each takes the colour its FNV-1a hash
// picks, or the next free one, so no two machines share a colour up to
// eight. Every machine of the workspace knows the same names, so each picks
// the same colours. A colour can change when a machine joins or leaves, so
// a screen draws the one it is given and keeps none.
func ColorsOf(names []string) map[string]int {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	out, taken := map[string]int{}, map[int]bool{}
	for _, n := range sorted {
		if _, ok := out[n]; ok {
			continue
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(n))
		c := int(h.Sum32() % Colors)
		for k := 0; k < Colors && taken[c]; k++ {
			c = (c + 1) % Colors
		}
		taken[c] = true
		out[n] = c
	}
	return out
}
