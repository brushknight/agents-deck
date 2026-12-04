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
	Problems Problems `json:"problems"`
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

// Node is one agent on the map. Gone: the team file names it, but the agent
// isn't on the deck any more (a ghost node).
type Node struct {
	ID     string  `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Parent string  `json:"parent"`
	Role   string  `json:"role"`
	Orphan bool    `json:"orphan"`
	Stuck  bool    `json:"stuck"`
	Gone   bool    `json:"gone,omitempty"`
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
	parents, err := f.Parents()
	if err != nil {
		parents = map[string]string{}
	}
	live := map[string]bool{}
	groups := map[string]bool{}
	for _, a := range agents {
		live[a.ID] = true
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
	var ghosts []string
	for _, id := range f.ids() {
		if !live[id] {
			ghosts = append(ghosts, id)
			live[id] = true // once
		}
	}
	sort.Strings(ghosts)
	for _, id := range ghosts {
		n := Node{ID: id, Parent: parents[id], Role: RoleMember, Gone: true}
		if n.Parent == "" && id != f.Root {
			n.Parent = f.Root // "" with no root
			n.DefaultParent = n.Parent != ""
		}
		if f.leads()[id] {
			n.Role = RoleLead
		}
		m.Nodes = append(m.Nodes, n)
	}
	for _, n := range m.Nodes {
		if n.Parent != "" {
			m.Lines = append(m.Lines, [2]string{n.Parent, n.ID})
		}
	}
	sort.Slice(m.Groups, func(i, j int) bool {
		return strings.ToLower(m.Groups[i].Project) < strings.ToLower(m.Groups[j].Project)
	})
	return m
}

// ids is every agent id the file names.
func (f File) ids() []string {
	var out []string
	if f.Root != "" {
		out = append(out, f.Root)
	}
	for _, t := range f.Teams {
		out = append(out, t.Lead)
		out = append(out, t.Members...)
	}
	for c, p := range f.ReportsTo {
		out = append(out, c, p)
	}
	return out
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
