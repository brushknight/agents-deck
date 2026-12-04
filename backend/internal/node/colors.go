package node

import (
	"hash/fnv"
	"sort"
)

// MachineColors is how many colours machines take turns in. Screens draw
// colour c as entry c of their palette, in this order (docs/protocol.md):
// teal #4FB3A6, yellow #E8B94A, blue #8FA8E8, pink #D97BA6, green #9BC46B,
// brown #C98B6B, purple #B48FE0, red #E07A5F.
const MachineColors = 8

// Colors gives each machine of a workspace its colour, 0..MachineColors-1:
// going through the names in order, each takes the colour its FNV-1a hash
// picks, or the next free one, so two machines share one only past eight.
// Every machine of the workspace knows the same names, so each picks the
// same colours. A colour can change when a machine joins or leaves.
func Colors(names []string) map[string]int {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	out, taken := map[string]int{}, map[int]bool{}
	for _, n := range sorted {
		if _, ok := out[n]; ok {
			continue
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(n))
		c := int(h.Sum32() % MachineColors)
		for k := 0; k < MachineColors && taken[c]; k++ {
			c = (c + 1) % MachineColors
		}
		taken[c] = true
		out[n] = c
	}
	return out
}

// Colors is this workspace's colours, this machine's included; empty
// without other machines (a deck of one shows none).
func (m *Manager) Colors() map[string]int {
	ms := m.List()
	if len(ms) == 0 {
		return map[string]int{}
	}
	names := []string{m.Name}
	for _, x := range ms {
		names = append(names, x.Name)
	}
	return Colors(names)
}
