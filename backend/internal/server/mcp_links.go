package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentproject"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrank"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hierarchyget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	linksvc "github.com/brushknight/agents-deck/backend/internal/application/services/link"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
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
		}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "link_agents", Title: "Link two agents",
		Description: "Links two agents: the agent map draws a line between them. " +
			"You may link agents ranked below you, and yourself with any agent. Needs scope admin.",
		InputSchema: schema([]string{"agent_id", "other_id"}, map[string]any{"agent_id": agentIDProp, "other_id": otherIDProp})},
	{Name: "unlink_agents", Title: "Unlink two agents",
		Description: "Removes the link between two agents. You may unlink agents ranked below you, and your own links. Needs scope admin.",
		InputSchema: schema([]string{"agent_id", "other_id"}, map[string]any{"agent_id": agentIDProp, "other_id": otherIDProp})},
	{Name: "set_rank", Title: "Set an agent's rank",
		Description: "Sets an agent's rank, 0 to 100 (every agent is 50 until it is set). Ranks order get_hierarchy and who may change what. " +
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

// linkArgs is the two agents of a link tool.
func linkArgs(a mcpArgs) (id, other string, err error) {
	if id, err = a.need("agent_id"); err != nil {
		return "", "", err
	}
	if other, err = a.need("other_id"); err != nil {
		return "", "", err
	}
	return id, other, nil
}

func toolLinkAgents(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, other, err := linkArgs(a)
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodPut, path: "/v1/links/" + id + "/" + other}
	c := linkset.LinkSetCommand{A: id, B: other, Caller: deviceCaller(who)}
	if _, _, err := mcpDo[linkset.LinkSetCommand, linksvc.Done](s, who, route, c, nil, nil); err != nil {
		return "", err
	}
	return "linked " + a.str("agent_id") + " with " + a.str("other_id"), nil
}

func toolUnlinkAgents(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, other, err := linkArgs(a)
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodDelete, path: "/v1/links/" + id + "/" + other}
	c := linkremove.LinkRemoveCommand{A: id, B: other, Caller: deviceCaller(who)}
	if _, _, err := mcpDo[linkremove.LinkRemoveCommand, linksvc.Done](s, who, route, c, nil, nil); err != nil {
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
	route := mcpRoute{method: http.MethodPut, path: "/v1/agents/" + id + "/rank", body: map[string]int{"rank": int(f)}}
	c := agentrank.AgentRankCommand{AgentID: id, Rank: int(f), Caller: deviceCaller(who)}
	_, remote, err := mcpDo[agentrank.AgentRankCommand, linksvc.Done](s, who, route, c,
		func(c *agentrank.AgentRankCommand) error { return httpapi.CheckRank(c.Rank) }, nil)
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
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
	route := mcpRoute{method: http.MethodPut, path: "/v1/agents/" + id + "/project", body: map[string]*string{"project": project},
		limit: 1024, tooLong: projectBodyHelp}
	c := agentproject.AgentProjectCommand{AgentID: id, Project: project, Caller: deviceCaller(who)}
	_, remote, err := mcpDo[agentproject.AgentProjectCommand, linksvc.Done](s, who, route, c, nil, nil)
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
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
	ls, err := mcpAsk[linklist.LinkListQuery, []links.Pair](s, who, linklist.LinkListQuery{Caller: deviceCaller(who)})
	if err != nil {
		return nil, err
	}
	return linksvc.Graph(ls, on), nil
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
func byRank(ids []string, on map[string]model.Agent) []string { return linksvc.ByRank(ids, on) }

// inProject: a is in project (its name, any case, or its id); "" is every agent.
func inProject(a model.Agent, project string) bool {
	return project == "" || a.Project != nil && (a.Project.ID == project || strings.EqualFold(a.Project.Name, project))
}

func toolGetHierarchy(s *Server, who devices.Device, a mcpArgs) (string, error) {
	out, err := bus.Ask[hierarchyget.HierarchyGetQuery, string](context.Background(), s.Commands(),
		hierarchyget.HierarchyGetQuery{AgentID: a.str("agent_id"), Caller: deviceCaller(who)})
	if errors.Is(err, apperrors.ErrForbidden) {
		return "", errors.New(err.Error() + ": create a token with a wider scope in Settings, MCP")
	}
	return out, err
}

// tops is every agent with no link to a higher rank, highest rank first.
func tops(g map[string][]string, on map[string]model.Agent) []string { return linksvc.Tops(g, on) }

// hierarchy writes the tree below each of roots (linksvc.Tree).
func hierarchy(roots []string, g map[string][]string, on map[string]model.Agent, now time.Time) string {
	return linksvc.Tree(roots, g, on, now)
}
