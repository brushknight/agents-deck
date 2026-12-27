package node

import machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"

// Color is this machine's colour in its workspace (domain/machine
// ColorsOf); 0 without other machines.
func (m *Manager) Color() int {
	ms := m.List()
	if len(ms) == 0 {
		return 0
	}
	return colorsOf(m.Name, ms)[m.Name]
}

// colorsOf is the workspace's colours: self and the machines it knows.
func colorsOf(self string, ms []Machine) map[string]int {
	names := make([]string, 0, len(ms)+1)
	names = append(names, self)
	for _, x := range ms {
		names = append(names, x.Name)
	}
	return machinerule.ColorsOf(names)
}
