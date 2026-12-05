package teams

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

func TestInProject(t *testing.T) {
	garden := &model.Project{ID: "p1", Name: "Garden app"}
	pond := &model.Project{ID: "p2", Name: "Pond"}
	// The team names its project by id; its lead works in another project's
	// folder and one member in no project at all.
	f := File{Version: 1, Teams: []Team{{Name: "Garden app", Project: "p1", Lead: "m7q2xd", Members: []string{"p4n8sa", "gone99"}}}}
	agents := []model.Agent{
		{ID: "m7q2xd", Title: "Garden lead", Project: pond},
		{ID: "p4n8sa", Title: "Garden engineer"},
		{ID: "r2v6tc", Title: "Garden design", Project: garden},
		{ID: "w9e1ka", Title: "Pond keeper", Project: pond},
	}
	got := func(p string) []string {
		in := InProject(f, agents, p)
		var ids []string
		for _, a := range agents {
			if in(a) {
				ids = append(ids, a.ID)
			}
		}
		return ids
	}
	for p, want := range map[string]string{
		"garden APP": "m7q2xd p4n8sa r2v6tc", // the name in any case reaches a team that names it by id
		"p1":         "m7q2xd p4n8sa r2v6tc",
		"Pond":       "m7q2xd w9e1ka", // the lead's own folder project still counts
		"Orchard":    "",
	} {
		if g := strings.Join(got(p), " "); g != want {
			t.Errorf("%s: %q, want %q", p, g, want)
		}
	}
	// A team member that isn't in the list is never added.
	in := InProject(f, agents, "p1")
	if in(model.Agent{ID: ""}) {
		t.Error("an agent with no id is in the project")
	}
}
