package teams

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// InProject says who is in project p (a project's name in any case, or its
// id): an agent whose folder is in that project, or one that leads or belongs
// to a team of that project in the team file, wherever its folder is. It only
// picks from agents, so a filter built on it narrows a list and never adds an
// agent the list didn't have.
//
// A team names its project by name or id, so the names and ids of the
// agents' own projects that match p count for the team too.
func InProject(f File, agents []model.Agent, p string) func(model.Agent) bool {
	names := map[string]bool{strings.ToLower(p): true}
	folderIn := func(a model.Agent) bool {
		return a.Project != nil && (a.Project.ID == p || strings.EqualFold(a.Project.Name, p))
	}
	for _, a := range agents {
		if folderIn(a) {
			names[strings.ToLower(a.Project.ID)] = true
			names[strings.ToLower(a.Project.Name)] = true
		}
	}
	delete(names, "")
	inTeam := map[string]bool{}
	for _, t := range f.Teams {
		if !names[strings.ToLower(t.Project)] {
			continue
		}
		inTeam[t.Lead] = true
		for _, m := range t.Members {
			inTeam[m] = true
		}
	}
	delete(inTeam, "")
	return func(a model.Agent) bool { return folderIn(a) || inTeam[a.ID] }
}
