package mcp

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
)

var projectProp = prop("string", "The project: its name (any case) or its id, from list_projects.")

func foldersProp(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

var projectTools = []Tool{
	{Name: "list_projects", Title: "List projects",
		Description: "The projects on this deck: id, name, folders (full paths), the tool and Claude account their agents start with, " +
			"and how many agents work in them now. An agent belongs to the project whose folder holds its working folder (the deepest wins).",
		InputSchema: schema(nil, map[string]any{}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "create_project", Title: "Create a project",
		Description: "Adds a project: a name and one or more folders that exist on this computer. A folder belongs to one project. Needs scope admin.",
		InputSchema: schema([]string{"name", "folders"}, map[string]any{
			"name":    prop("string", "Its name, at most 40 characters, no slashes."),
			"folders": foldersProp("Full paths (or ~/…), at most 20; agents start in the first by default."),
			"tool":    map[string]any{"type": "string", "enum": []string{"claude", "codex", "shell"}, "description": "What its agents start with (default claude)."},
			"account": prop("string", "claude only: the Claude account its agents start in (default: the default one)."),
		})},
	{Name: "update_project", Title: "Change a project",
		Description: "Renames a project, adds or removes folders, or changes its tool or account. Leave out what stays. " +
			"Its id stays the same. Needs scope admin.",
		InputSchema: schema([]string{"project"}, map[string]any{
			"project":        projectProp,
			"name":           prop("string", "A new name."),
			"add_folders":    foldersProp("Folders to add (full paths or ~/…)."),
			"remove_folders": foldersProp("Folders to take off; a project keeps at least one."),
			"tool":           map[string]any{"type": "string", "enum": []string{"", "claude", "codex", "shell"}, "description": "What its agents start with; \"\" is claude."},
			"account":        prop("string", "The Claude account its agents start in; \"\" is the default one."),
		})},
	{Name: "remove_project", Title: "Remove a project",
		Description: "Takes a project off the list. Its folders and agents stay as they are; the agents just have no project. Needs scope admin.",
		InputSchema: schema([]string{"project"}, map[string]any{"project": projectProp})},
}

// strs reads a list of strings (or one string) from the arguments.
func (a mcpArgs) strs(k string) []string {
	switch v := a[k].(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// optStr is a string argument that was given, "" included (nil: left out).
func (a mcpArgs) optStr(k string) *string {
	if _, ok := a[k].(string); !ok {
		return nil
	}
	v := a.str(k)
	return &v
}

func (s *Server) projectBook() (controller.ProjectBook, error) {
	if s.d().Projects == nil {
		return nil, errors.New("projects are not available on this service")
	}
	return s.d().Projects, nil
}

// mcpSend sends an MCP tool's command through the bus, which checks the
// token's scope and writes the audit line. A refusal reads as it always
// has: what the token may do, and what to make instead.
func mcpSend[M bus.Message, R any](s *Server, who devices.Device, tool string, m M) (R, error) {
	r, err := bus.Send[M, R](bus.WithLockWait(context.Background(), s.LockWait()), s.Commands(), m)
	var refused *bus.RefusedError
	if errors.As(err, &refused) {
		return r, fmt.Errorf("%s may %s, %s needs %s: create a token with scope %s in Settings, MCP",
			who.Name, who.Scope, tool, refused.Need, refused.Need)
	}
	return r, err
}

// projectChanged notes a project change made over MCP once it reached the
// project list (the bus wrote its audit line).
func (s *Server) projectChanged(who devices.Device, res projectsvc.Changed, action, detail string, err error) {
	if len(res.Lines()) == 0 {
		return
	}
	if s.d().Devices != nil {
		s.d().Devices.Seen(who.Name)
	}
	if err == nil {
		log.Printf("mcp: %s: %s %s", who.Name, action, detail)
	}
}

func toolListProjects(s *Server, who devices.Device, _ mcpArgs) (string, error) {
	book, err := s.projectBook()
	if err != nil {
		return "", err
	}
	list := book.ListProjects()
	if agents, err := s.agents(who); err == nil {
		count := map[string]int{}
		for _, a := range agents {
			if a.Project != nil {
				count[a.Project.ID]++
			}
		}
		for i := range list {
			list[i].Agents = count[list[i].ID]
		}
	}
	return asJSON(map[string]any{"projects": list}), nil
}

func toolCreateProject(s *Server, who devices.Device, a mcpArgs) (string, error) {
	name := a.str("name")
	res, err := mcpSend[projectcreate.ProjectCreateCommand, projectsvc.Changed](s, who, "create_project", projectcreate.ProjectCreateCommand{
		Project: name, Folders: a.strs("folders"), Tool: a.str("tool"), Account: a.str("account"), Caller: deviceCaller(who)})
	s.projectChanged(who, res, "create project", name, err)
	if err != nil {
		return "", err
	}
	return asJSON(res.Project), nil
}

func toolUpdateProject(s *Server, who devices.Device, a mcpArgs) (string, error) {
	project := a.str("project")
	res, err := mcpSend[projectupdate.ProjectUpdateCommand, projectsvc.Changed](s, who, "update_project", projectupdate.ProjectUpdateCommand{
		Project: project, NewName: a.optStr("name"), Tool: a.optStr("tool"), Account: a.optStr("account"),
		AddFolders: a.strs("add_folders"), RemoveFolders: a.strs("remove_folders"), Caller: deviceCaller(who)})
	s.projectChanged(who, res, "change project", project, err)
	if err != nil {
		return "", err
	}
	return asJSON(res.Project), nil
}

func toolRemoveProject(s *Server, who devices.Device, a mcpArgs) (string, error) {
	project := a.str("project")
	res, err := mcpSend[projectremove.ProjectRemoveCommand, projectsvc.Changed](s, who, "remove_project", projectremove.ProjectRemoveCommand{
		Project: project, Caller: deviceCaller(who)})
	s.projectChanged(who, res, "remove project", project, err)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"removed": project}), nil
}
