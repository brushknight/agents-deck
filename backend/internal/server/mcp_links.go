package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

// MCP tools for links between agents and ranks: the agent map's lines
// (links.go has the API and who may change what).

var otherIDProp = prop("string", "The other agent's id from list_agents.")

var linkTools = []mcpTool{
	{Name: "get_hierarchy", Title: "Get the hierarchy",
		Description: "The agents below one agent, all the way down, as a short plain-text tree: an agent is below another when they are linked " +
			"and it ranks lower. One line per agent: id, title, status, rank, how long it has waited, stuck. Then the agents linked with it " +
			"at the same or a higher rank, marked connected. Without agent_id: the calling agent's; when the deck can't tell who is calling, " +
			"every agent with no link above it, highest rank first, each with the agents below it.",
		InputSchema: schema(nil, map[string]any{
			"agent_id": prop("string", "The agent at the top (default: the agent calling)."),
			"project": prop("string", "Only agents in this project below it: its name (any case) or its id. The tree stops at an agent "+
				"outside the project, so project agents below that one aren't shown."),
			"problems_only": prop("boolean", "Only agents below that are stuck or have an error, and the agents on the way to them. Default false."),
		}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "link_agents", Title: "Link two agents",
		Description: "Links two agents: the agent map draws a line between them, the one with the higher rank on top. " +
			"You may link agents ranked below you, and yourself with any agent. Needs scope admin.",
		InputSchema: schema([]string{"agent_id", "other_id"}, map[string]any{"agent_id": agentIDProp, "other_id": otherIDProp})},
	{Name: "unlink_agents", Title: "Unlink two agents",
		Description: "Removes the link between two agents. You may unlink agents ranked below you, and your own links. Needs scope admin.",
		InputSchema: schema([]string{"agent_id", "other_id"}, map[string]any{"agent_id": agentIDProp, "other_id": otherIDProp})},
	{Name: "set_rank", Title: "Set an agent's rank",
		Description: "Sets an agent's rank, 0 to 100 (every agent is 50 until it is set). Higher ranks sit above lower ones on the agent map. " +
			"You may rank agents below you, to a rank below yours, and lower your own. Needs scope admin.",
		InputSchema: schema([]string{"agent_id", "rank"}, map[string]any{"agent_id": agentIDProp,
			"rank": map[string]any{"type": "integer", "minimum": 0, "maximum": 100, "description": "0 to 100."}})},
	{Name: "set_project", Title: "Set an agent's project",
		Description: "Puts an agent in a project whatever its folder, or in none. from_folder goes back to the project of its folder. " +
			"You may set your own project and that of agents ranked below you. Needs scope admin.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{"agent_id": agentIDProp,
			"project":     prop("string", "A project from list_projects (its name or id); \"\" for none."),
			"from_folder": prop("boolean", "Go back to the project of its folder (leave project out)."),
		})},
}

func init() {
	mcpToolFuncs["get_hierarchy"] = toolGetHierarchy
	mcpToolFuncs["link_agents"] = toolLinkAgents
	mcpToolFuncs["unlink_agents"] = toolUnlinkAgents
	mcpToolFuncs["set_rank"] = toolSetRank
	mcpToolFuncs["set_project"] = toolSetProject
	mcpTools = append(mcpTools, linkTools...)
}

// callingAgent is the agent an MCP call comes from ("" when the deck can't
// tell): who's name is mcp:<token>/<agent id>.
func callingAgent(who devices.Device) string {
	rest, ok := strings.CutPrefix(who.Name, "mcp:")
	if !ok {
		return ""
	}
	_, agent, _ := strings.Cut(rest, "/")
	return agent
}

func linkPath(a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	other, err := a.need("other_id")
	if err != nil {
		return "", err
	}
	return "/v1/links/" + url.PathEscape(id) + "/" + url.PathEscape(other), nil
}

func toolLinkAgents(s *Server, who devices.Device, a mcpArgs) (string, error) {
	p, err := linkPath(a)
	if err != nil {
		return "", err
	}
	if _, err := s.call(who, http.MethodPut, p, nil); err != nil {
		return "", err
	}
	return "linked " + a.str("agent_id") + " with " + a.str("other_id"), nil
}

func toolUnlinkAgents(s *Server, who devices.Device, a mcpArgs) (string, error) {
	p, err := linkPath(a)
	if err != nil {
		return "", err
	}
	if _, err := s.call(who, http.MethodDelete, p, nil); err != nil {
		return "", err
	}
	return "unlinked " + a.str("agent_id") + " from " + a.str("other_id"), nil
}

func toolSetRank(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	f, ok := a["rank"].(float64)
	if !ok || f != float64(int(f)) {
		return "", errors.New("rank is required: a whole number, 0 to 100")
	}
	if _, err := s.call(who, http.MethodPut, "/v1/agents/"+url.PathEscape(id)+"/rank", map[string]int{"rank": int(f)}); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s ranks %d", id, int(f)), nil
}

func toolSetProject(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	project := a.optStr("project")
	switch {
	case a.flag("from_folder") && project != nil:
		return "", errors.New("give project or from_folder, not both")
	case !a.flag("from_folder") && project == nil:
		return "", errors.New("give project (\"\" for none) or from_folder")
	}
	if _, err := s.call(who, http.MethodPut, "/v1/agents/"+url.PathEscape(id)+"/project", map[string]*string{"project": project}); err != nil {
		return "", err
	}
	switch {
	case project == nil:
		return id + " is in the project of its folder", nil
	case *project == "":
		return id + " is in no project", nil
	}
	return id + " is in project " + *project, nil
}

// linkSides is an agent's links by the other end's rank: below, the same, or
// above its own.
type linkSides struct {
	Below []string `json:"below,omitempty"`
	Same  []string `json:"same,omitempty"`
	Above []string `json:"above,omitempty"`
}

// linkGraph is who each agent is linked with (agents on the deck only).
func (s *Server) linkGraph(who devices.Device, on map[string]model.Agent) (map[string][]string, error) {
	out, err := s.call(who, http.MethodGet, "/v1/links", nil)
	if err != nil {
		return nil, err
	}
	var r struct{ Links [][2]string }
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, err
	}
	g := map[string][]string{}
	for _, l := range r.Links {
		if _, ok := on[l[0]]; !ok {
			continue
		}
		if _, ok := on[l[1]]; !ok {
			continue
		}
		g[l[0]] = append(g[l[0]], l[1])
		g[l[1]] = append(g[l[1]], l[0])
	}
	return g, nil
}

// sidesOf splits id's links by rank, each side highest rank first.
func sidesOf(id string, g map[string][]string, on map[string]model.Agent) *linkSides {
	if len(g[id]) == 0 {
		return nil
	}
	others := byRank(g[id], on)
	var l linkSides
	mine := on[id].Rank
	for _, o := range others {
		switch r := on[o].Rank; {
		case r < mine:
			l.Below = append(l.Below, o)
		case r == mine:
			l.Same = append(l.Same, o)
		default:
			l.Above = append(l.Above, o)
		}
	}
	return &l
}

// byRank sorts ids highest rank first, then by id.
func byRank(ids []string, on map[string]model.Agent) []string {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b string) int {
		if c := cmp.Compare(on[b].Rank, on[a].Rank); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return out
}

func inProject(a model.Agent, project string) bool {
	return project == "" || a.Project != nil && (a.Project.ID == project || strings.EqualFold(a.Project.Name, project))
}

func toolGetHierarchy(s *Server, who devices.Device, a mcpArgs) (string, error) {
	root := a.str("agent_id")
	if root == "" {
		root = callingAgent(who)
	}
	list, err := s.agents(who)
	if err != nil {
		return "", err
	}
	on := make(map[string]model.Agent, len(list))
	for _, ag := range list {
		on[ag.ID] = ag
	}
	if _, ok := on[root]; root != "" && !ok {
		return "", fmt.Errorf("no agent %s on the deck: list_agents shows the ids", root)
	}
	g, err := s.linkGraph(who, on)
	if err != nil {
		return "", err
	}
	opt := treeOpts{project: a.str("project"), problems: a.flag("problems_only")}
	if root == "" {
		// Nobody to start from (claude.ai, the desktop app, a token used
		// outside the deck): start from the top of every tree.
		return hierarchy(tops(g, on, opt.project), opt, g, on, time.Now()), nil
	}
	return hierarchy([]string{root}, opt, g, on, time.Now()), nil
}

// treeOpts filter get_hierarchy's tree below its top agents.
type treeOpts struct {
	project  string // only agents in this project below the top
	problems bool   // only stuck or error agents, and the agents on the way to them
}

// tops is every agent with no link to a higher rank, highest rank first
// (with project: only that project's).
func tops(g map[string][]string, on map[string]model.Agent, project string) []string {
	var out []string
	for id, a := range on {
		if !inProject(a, project) {
			continue
		}
		top := true
		for _, o := range g[id] {
			if _, ok := on[o]; ok && on[o].Rank > a.Rank {
				top = false
				break
			}
		}
		if top {
			out = append(out, id)
		}
	}
	return byRank(out, on)
}

func problem(a model.Agent) bool { return a.Stuck || a.Status == model.Error }

// hierarchy writes the tree below each of roots: each agent's links of
// lower rank, all the way down (ranks fall at every step, so it ends). An
// agent reached a second time is named, not repeated. One root also lists
// the agents linked with it at the same or a higher rank.
func hierarchy(roots []string, opt treeOpts, g map[string][]string, on map[string]model.Agent, now time.Time) string {
	below := func(id string) []string {
		var out []string
		for _, o := range byRank(g[id], on) {
			if _, ok := on[o]; ok && on[o].Rank < on[id].Rank && inProject(on[o], opt.project) {
				out = append(out, o)
			}
		}
		return out
	}
	// With problems: an agent is shown when it, or one below it, has one.
	keep := map[string]bool{}
	var kept func(id string) bool
	kept = func(id string) bool {
		if k, ok := keep[id]; ok {
			return k
		}
		keep[id] = problem(on[id])
		for _, o := range below(id) {
			if kept(o) {
				keep[id] = true
			}
		}
		return keep[id]
	}
	var b strings.Builder
	seen := map[string]bool{}
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		if seen[id] {
			fmt.Fprintf(&b, "%s (above)\n", id)
			return
		}
		seen[id] = true
		b.WriteString(hierarchyLine(on[id], now))
		b.WriteByte('\n')
		for _, o := range below(id) {
			if !opt.problems || kept(o) {
				walk(o, depth+1)
			}
		}
	}
	shown := 0
	for _, r := range roots {
		if len(roots) > 1 && opt.problems && !kept(r) {
			continue
		}
		before := len(seen)
		walk(r, 0)
		if len(roots) == 1 && len(seen) == before+1 {
			if opt.problems {
				b.WriteString("  (no problems below)\n")
			} else {
				b.WriteString("  (nobody below)\n")
			}
		}
		shown++
	}
	if shown == 0 {
		if opt.problems {
			b.WriteString("(no stuck or error agents)\n")
		} else {
			b.WriteString("(no agents)\n")
		}
	}
	if len(roots) != 1 {
		return b.String()
	}
	root := roots[0]
	var conn []string
	for _, o := range byRank(g[root], on) {
		if _, ok := on[o]; ok && on[o].Rank >= on[root].Rank {
			conn = append(conn, hierarchyLine(on[o], now))
		}
	}
	if len(conn) > 0 {
		b.WriteString("connected, same or higher rank:\n")
		for _, l := range conn {
			b.WriteString("  " + l + "\n")
		}
	}
	return b.String()
}

func hierarchyLine(a model.Agent, now time.Time) string {
	l := fmt.Sprintf("%s %q %s rank %d", a.ID, a.Title, a.Status, a.Rank)
	if a.Status == model.Waiting && !a.StatusSince.IsZero() {
		l += " waited " + now.Sub(a.StatusSince).Round(time.Minute).String()
	}
	if a.Stuck {
		l += " stuck"
	}
	return l
}
