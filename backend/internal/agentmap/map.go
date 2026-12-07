// Package agentmap is the agent map: where each agent sits in a named view
// (map-views.json), the frame around each project's agents, and a line per
// link between two agents (sent [higher rank, lower rank]; the page draws it
// from the tile higher on the map). It reads
// the links and the agents; it never changes them.
package agentmap

import (
	"regexp"
	"sort"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// DefaultView is the view GET /v1/map shows when none is named.
const DefaultView = "Desk"

var viewRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,39}$`)

// ValidView says whether name can name a view: up to 40 letters, digits,
// spaces, dashes and underscores, starting with a letter or digit.
func ValidView(name string) bool { return viewRe.MatchString(name) }

// Map is GET /v1/map: the agent map of one view. It names agents by id and
// leaves the rest about them to /v1/state.
type Map struct {
	View   View    `json:"view"`
	Nodes  []Node  `json:"nodes"`
	Groups []Group `json:"groups"`
	// Lines is one per link between two agents on the map: [higher rank,
	// lower rank]; for two of the same rank, the smaller id first.
	Lines   [][2]string    `json:"lines"`
	Traffic []traffic.Pair `json:"traffic"`
	// Problems lists the agents a wall shows first, by id: what boards get
	// over Deck Link (they can't draw the map).
	Problems Problems `json:"problems"`
}

// Problems is the map's problem lists, in node order.
type Problems struct {
	Stuck []string `json:"stuck"`
	Error []string `json:"error"`
}

// View is a named layout ("Desk", "Wall") and where it opens.
type View struct {
	Name   string  `json:"name"`
	Zoom   float64 `json:"zoom"`
	Center Point   `json:"center"`
	// Arranged is the arrangement the positions follow; PUT
	// /v1/map/views/{name} sends it back with a zoom or centre.
	Arranged int `json:"arranged"`
}

// Point is a spot on the map.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Node is one agent on the deck, on the map: its tile's top-left corner.
type Node struct {
	ID    string  `json:"id"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Rank  int     `json:"rank"`
	Stuck bool    `json:"stuck"`
}

// Group is the frame around one project's agents.
type Group struct {
	Project string  `json:"project"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
}

// Build is the map of view for these agents and links. Groups go by project
// name, ignoring case. Positions and traffic are empty here: Views.Place and
// the traffic log fill them.
func Build(agents []model.Agent, pairs []links.Pair, view string) Map {
	m := Map{View: View{Name: view, Zoom: 1}, Nodes: []Node{}, Groups: []Group{}, Lines: [][2]string{}, Traffic: []traffic.Pair{},
		Problems: Problems{Stuck: []string{}, Error: []string{}}}
	rank := map[string]int{}
	groups := map[string]bool{}
	for _, a := range agents {
		rank[a.ID] = a.Rank
		m.Nodes = append(m.Nodes, Node{ID: a.ID, Rank: a.Rank, Stuck: a.Stuck})
		if a.Project != nil && a.Project.Name != "" {
			if k := strings.ToLower(a.Project.Name); !groups[k] {
				groups[k] = true
				m.Groups = append(m.Groups, Group{Project: a.Project.Name})
			}
		}
		if a.Stuck {
			m.Problems.Stuck = append(m.Problems.Stuck, a.ID)
		}
		if a.Status == model.Error {
			m.Problems.Error = append(m.Problems.Error, a.ID)
		}
	}
	// Only agents on the map are drawn: a link to an agent that isn't (one
	// that's gone, or another's view leaves out) has no line.
	for _, p := range pairs {
		ra, okA := rank[p[0]]
		rb, okB := rank[p[1]]
		switch {
		case !okA || !okB:
		case rb > ra:
			m.Lines = append(m.Lines, [2]string{p[1], p[0]})
		default:
			m.Lines = append(m.Lines, [2]string{p[0], p[1]})
		}
	}
	sort.Slice(m.Groups, func(i, j int) bool {
		return strings.ToLower(m.Groups[i].Project) < strings.ToLower(m.Groups[j].Project)
	})
	return m
}
