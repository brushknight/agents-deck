package server

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/teams"
)

// get_hierarchy: who reports to whom, as a plain-text tree (teams.Tree).

var hierarchyTool = mcpTool{Name: "get_hierarchy", Title: "Get the hierarchy",
	Description: "Who reports to whom, as a short plain-text tree: one line per agent (id, title, status, how long it has waited, stuck), " +
		"indented under its lead, with team names as headings, agents the team file doesn't name under the root (marked solo only " +
		"when there is no root), and a last line of orphans (agents whose lead in the team file is gone). Pass project to see one project (agents whose folder is in it, and the members and leads of its teams in the team file), problems_only for only the stuck, " +
		"error and orphan agents (with the leads above them).",
	InputSchema: schema(nil, map[string]any{
		"project":       prop("string", "Only this project's agents: its name (any case) or its id. Its teams' members and leads count, wherever their folders are."),
		"problems_only": prop("boolean", "Only agents that are stuck, in error or orphans."),
	}),
	Annotations: map[string]any{"readOnlyHint": true}}

func toolGetHierarchy(s *Server, who devices.Device, a mcpArgs) (string, error) {
	list, err := s.agents(who)
	if err != nil {
		return "", err
	}
	f, err := s.teamsFor(who)
	if err != nil {
		return "", err
	}
	return teams.Tree(f, list, teams.TreeOpts{Project: a.str("project"), ProblemsOnly: a.flag("problems_only")}, time.Now()), nil
}

// teamsFor is the team file, read with who's own scope.
func (s *Server) teamsFor(who devices.Device) (teams.File, error) {
	raw, err := s.call(who, http.MethodGet, "/v1/teams", nil)
	if err != nil {
		return teams.File{}, err
	}
	var f teams.File
	if err := json.Unmarshal(raw, &f); err != nil {
		return teams.File{}, err
	}
	return f, nil
}
