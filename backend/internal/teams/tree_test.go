package teams

import (
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

func TestTree(t *testing.T) {
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	garden := &model.Project{ID: "p1", Name: "Garden app"}
	f := File{Version: 1, Root: "k3f9a2", Teams: []Team{{Name: "Garden app", Project: "garden app", Lead: "m7q2xd", Members: []string{"p4n8sa", "r2v6tc"}}}}
	agents := []model.Agent{
		{ID: "k3f9a2", Title: "Night shift", Status: model.Idle},
		{ID: "m7q2xd", Title: "Garden lead", Status: model.Running, Project: garden},
		{ID: "p4n8sa", Title: "Garden engineer", Status: model.Waiting, StatusSince: now.Add(-34 * time.Minute), Stuck: true, Project: garden},
		{ID: "r2v6tc", Title: "Garden design", Status: model.Error, Project: garden},
		{ID: "w9e1ka", Title: "Research", Status: model.Idle},
		{ID: "x1y2z3", Title: "Garden QA", Status: model.Idle, Project: garden},
	}
	Place(f, agents)
	want := `lead k3f9a2 "Night shift" idle
  Garden app
    m7q2xd "Garden lead" working
      p4n8sa "Garden engineer" waiting 34m  stuck
      r2v6tc "Garden design" error
  w9e1ka "Research" idle
  x1y2z3 "Garden QA" idle
`
	if got := Tree(f, agents, TreeOpts{}, now); got != want {
		t.Errorf("tree:\n%s\nwant:\n%s", got, want)
	}
	problems := `lead k3f9a2 "Night shift" idle
  Garden app
    m7q2xd "Garden lead" working
      p4n8sa "Garden engineer" waiting 34m  stuck
      r2v6tc "Garden design" error
`
	if got := Tree(f, agents, TreeOpts{ProblemsOnly: true}, now); got != problems {
		t.Errorf("problems only:\n%s", got)
	}
	// A team member whose folder is in no project is still the project's.
	agents[3].Project = nil
	if got := Tree(f, agents, TreeOpts{Project: "Garden APP"}, now); !strings.Contains(got, "r2v6tc \"Garden design\" error") || strings.Contains(got, "Research") {
		t.Errorf("project with a member elsewhere:\n%s", got)
	}
	agents[3].Project = garden
	if got := Tree(f, agents, TreeOpts{Project: "nope"}, now); got != "no agents\n" {
		t.Errorf("no match: %q", got)
	}
	// No root: agents the file doesn't name stand alone, marked solo.
	solo := []model.Agent{agents[4]}
	Place(Empty(), solo)
	if got := Tree(Empty(), solo, TreeOpts{}, now); got != "w9e1ka \"Research\" idle  solo\n" {
		t.Errorf("no team file: %q", got)
	}
	// A lead that is gone: its reports are orphans, with the reason.
	Place(f, agents[2:4])
	if got := Tree(f, agents[2:4], TreeOpts{}, now); got != "orphans: p4n8sa \"Garden engineer\" (Garden app: lead m7q2xd gone), r2v6tc \"Garden design\" (Garden app: lead m7q2xd gone)\n" {
		t.Errorf("gone lead: %q", got)
	}
}
