// Package agentmap is the agent map: where each agent's tile sits
// (positions.json), and which links and traffic to draw between the tiles.
// It reads the links and the agents; it never changes them. Ranks play no
// part here: the page draws lines by where the tiles are.
package agentmap

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// Map is GET /v1/map. It names agents by id and leaves the rest about them
// (status, stuck, project) to /v1/state.
type Map struct {
	Zoom   float64 `json:"zoom"`
	Center Point   `json:"center"`
	Nodes  []Node  `json:"nodes"`
	// Lines is one per link whose two agents are both on the map, as
	// links.Pair has it (the smaller id first).
	Lines   [][2]string    `json:"lines"`
	Traffic []traffic.Pair `json:"traffic"`
}

// Point is a spot on the map, in map units (a tile is 120 square).
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Node is one agent on the map: its tile's top-left corner.
type Node struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

// Agent is what placing needs to know about one agent on the deck.
type Agent struct {
	ID      string
	Project string // its project's name, "" for none
}

// Build is the map of these agents, in their order, at these spots (an
// agent with none sits at 0, 0), with a line for each link between two of
// them. Traffic is empty: the server fills it from the traffic log.
func Build(agents []Agent, pairs []links.Pair, spots map[string]Spot) Map {
	m := Map{Zoom: 1, Nodes: make([]Node, 0, len(agents)), Lines: [][2]string{}, Traffic: []traffic.Pair{}}
	on := make(map[string]bool, len(agents))
	for _, a := range agents {
		on[a.ID] = true
		s := spots[a.ID]
		m.Nodes = append(m.Nodes, Node{ID: a.ID, X: s.X, Y: s.Y})
	}
	// A link to an agent not on the map (gone, or left out of the caller's
	// view) has no line.
	for _, p := range pairs {
		if on[p[0]] && on[p[1]] {
			m.Lines = append(m.Lines, [2]string{p[0], p[1]})
		}
	}
	return m
}

// FromDeck is what placing needs of the deck's agents, in their order.
func FromDeck(in []model.Agent) []Agent {
	out := make([]Agent, 0, len(in))
	for _, a := range in {
		m := Agent{ID: a.ID}
		if a.Project != nil {
			m.Project = a.Project.Name
		}
		out = append(out, m)
	}
	return out
}
