package teams

import (
	"regexp"
	"sort"
	"strings"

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
// leaves everything else about them to /v1/state.
type Map struct {
	View    View           `json:"view"`
	Nodes   []Node         `json:"nodes"`
	Groups  []Group        `json:"groups"`
	Lines   [][2]string    `json:"lines"` // [parent, child]: hierarchy lines, from the team file only
	Traffic []traffic.Pair `json:"traffic"`
	// Problems lists the agents a wall shows first, by id: what boards get
	// over Deck Link (they can't draw the map).
	Problems Problems        `json:"problems"`
	order    []string        // the team file's team leads, in its order (arrange)
	named    map[string]bool // every agent the team file names
	deck     map[string]bool // every agent on the deck, when known (see OnDeck)
	root     string          // the team file's top agent, when it is on the map
}

// OnDeck tells the map every agent on the deck, all of them, not only the
// ones a caller sees: the spots of agents neither on it nor named in the
// team file are then dropped from the view as it is placed. Call it only
// once the deck has its full agent list.
func (m *Map) OnDeck(ids []string) {
	m.deck = make(map[string]bool, len(ids))
	for _, id := range ids {
		m.deck[id] = true
	}
}

// Problems is the map's problem lists, live agents only, in node order.
type Problems struct {
	Stuck  []string `json:"stuck"`
	Error  []string `json:"error"`
	Orphan []string `json:"orphan"`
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

// Node is one agent on the deck, on the map.
type Node struct {
	ID     string  `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Parent string  `json:"parent"`
	Role   string  `json:"role"`
	Orphan bool    `json:"orphan"`
	Stuck  bool    `json:"stuck"`
	// DefaultParent: the team file doesn't name this agent's parent; it reports
	// to the root by default (Place). The map draws such a line faint.
	DefaultParent bool `json:"defaultParent,omitempty"`
}

// Group is the frame around one project's agents.
type Group struct {
	Project string  `json:"project"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
}

// BuildMap is the map of view for these agents (already placed: Place). Groups
// go by project name, ignoring case. Positions and traffic are empty here:
// the views file and the traffic log fill them.
func BuildMap(f File, agents []model.Agent, view string) Map {
	m := Map{View: View{Name: view, Zoom: 1}, Nodes: []Node{}, Groups: []Group{}, Lines: [][2]string{}, Traffic: []traffic.Pair{},
		Problems: Problems{Stuck: []string{}, Error: []string{}, Orphan: []string{}}}
	for _, t := range f.Teams {
		m.order = append(m.order, t.Lead)
	}
	parents, err := f.Parents()
	if err != nil {
		parents = map[string]string{}
	}
	m.named = map[string]bool{}
	if f.Root != "" {
		m.named[f.Root] = true
	}
	for _, t := range f.Teams {
		m.named[t.Lead] = true
		for _, id := range t.Members {
			m.named[id] = true
		}
	}
	for id, p := range f.ReportsTo {
		m.named[id], m.named[p] = true, true
	}
	live := map[string]bool{}
	groups := map[string]bool{}
	for _, a := range agents {
		live[a.ID] = true
		if a.ID == f.Root {
			m.root = a.ID
		}
		m.Nodes = append(m.Nodes, Node{ID: a.ID, Parent: a.Parent, Role: a.Role, Orphan: a.Orphan, Stuck: a.Stuck,
			DefaultParent: a.Parent != "" && parents[a.ID] == ""})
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
		if a.Orphan {
			m.Problems.Orphan = append(m.Problems.Orphan, a.ID)
		}
	}
	// Only agents on the deck are drawn: an id the team file names that isn't
	// on the deck has no node and no line (its reports keep the orphan badge).
	for _, n := range m.Nodes {
		if n.Parent != "" && live[n.Parent] {
			m.Lines = append(m.Lines, [2]string{n.Parent, n.ID})
		}
	}
	sort.Slice(m.Groups, func(i, j int) bool {
		return strings.ToLower(m.Groups[i].Project) < strings.ToLower(m.Groups[j].Project)
	})
	return m
}

// leads is the agents that lead: the root, team leads, and anyone with a report.
func (f File) leads() map[string]bool {
	out := map[string]bool{}
	if f.Root != "" {
		out[f.Root] = true
	}
	for _, t := range f.Teams {
		out[t.Lead] = true
	}
	parents, _ := f.Parents()
	for _, p := range parents {
		out[p] = true
	}
	return out
}
