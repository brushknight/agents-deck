package records_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// A machine that leaves keeps its projects, and the ids that became them:
// an agent set to its own old id (merged into the same name made
// elsewhere) is still in the project.
func TestCarryAcrossALeaveKeepsAliases(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	pa, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	b.w.step(time.Second)
	pb, err := b.book.Add(project.Project{Name: "Shop", Folders: []string{"/srv/shop"}})
	must(t, err)
	sync2(t, a, b)
	if project.Find(b.book.List(), pb.ID) < 0 {
		t.Fatal("setup: alias not found before reset")
	}
	must(t, b.f.ResetFor(feed.ResetLeft))
	b.watch.Once()
	list := b.book.List()
	if i := project.Find(list, pb.ID); i < 0 || list[i].ID != pa.ID {
		t.Errorf("after leaving, attic's own old id %s finds no project (studio's id %s): %+v", pb.ID, pa.ID, list)
	}
}

// A machine whose copy went stale (410) carries nothing across the reset:
// a project the workspace removed meanwhile stays removed everywhere.
func TestStaleResetBringsNothingBack(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	sync2(t, a, b)
	_, err = b.book.ChangeProject("shop", controllerChange([]string{"/srv/shop"}, nil))
	must(t, err)
	sync2(t, a, b)
	a.w.step(time.Minute)
	must(t, a.book.Remove("shop")) // attic is away and doesn't see it
	b.w.step(2 * time.Minute)
	must(t, b.f.ResetFor(feed.ResetStale)) // attic's copy is refused (410) and starts over
	b.watch.Once()
	sync2(t, a, b)
	if i := project.Find(a.book.List(), "shop"); i >= 0 {
		t.Errorf("shop, removed on studio, is back on studio after attic's reset: %+v", a.book.List()[i])
	}
	if i := project.Find(b.book.List(), "shop"); i >= 0 {
		t.Errorf("shop, removed on studio, is on attic after its reset: %+v", b.book.List()[i])
	}
}

// Tags added on two machines at once can add up past 20: the list shows
// 20, and the project can still be edited through MCP (or a page that
// doesn't send tags).
func TestTagsPastTheCapDontBlockEdits(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	sync2(t, a, b)
	var ta, tb []string
	for i := range 11 {
		ta = append(ta, fmt.Sprintf("a%d", i))
		tb = append(tb, fmt.Sprintf("b%d", i))
	}
	_, err = a.book.Edit("shop", func(p *project.Project) error { p.Tags = ta; return nil })
	must(t, err)
	_, err = b.book.Edit("shop", func(p *project.Project) error { p.Tags = tb; return nil })
	must(t, err)
	sync2(t, a, b)
	if n := len(find(t, a, "shop").Tags); n != project.MaxTags {
		t.Errorf("shop shows %d tags, want %d", n, project.MaxTags)
	}
	name := "shop2"
	if _, err := a.book.ChangeProject("shop", controllerChange(nil, nil)); err != nil {
		t.Errorf("a no-op MCP change of shop fails: %v", err)
	}
	if _, err := a.book.ChangeProject("shop", struct2(name)); err != nil {
		t.Errorf("renaming shop through MCP fails: %v", err)
	}
}

// Another machine can't give this machine a folder: a `studio:` folder
// attic added isn't one of studio's, so no agent starts there.
func TestFolderAddedByAnotherMachineIsntOurs(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	pa, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	sync2(t, a, b)
	// attic writes studio's folder (not its own) to the project, first in order after a reorder.
	must(t, b.f.Do(feed.AddOp(records.CollProjects, pa.ID+"/folders", "studio:/")))
	sync2(t, a, b)
	p := find(t, a, "shop")
	if slices.Contains(p.Folders, "/") {
		t.Errorf("studio lists %v as its own folders of shop (written by attic); start may pick /", p.Folders)
	}
	// Nor does a reset carry it as studio's own.
	must(t, a.f.ResetFor(feed.ResetLeft))
	a.watch.Once()
	if p := find(t, a, "shop"); slices.Contains(p.Folders, "/") {
		t.Errorf("after leaving, studio lists %v as its own folders of shop", p.Folders)
	}
}

// An import tried again after the map placed the agents (a first import
// that failed) brings positions.json's layout back over the placed tiles.
func TestRetriedImportKeepsTheLayout(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	must(t, a.pos.Place([]agentmap.Agent{{ID: "k1"}, {ID: "k2"}}))
	old, _ := json.Marshal(map[string]any{"version": agentmap.Version, "zoom": 1,
		"agents": map[string]agentmap.Spot{"k1": {X: 9000, Y: 9000, Hand: true}}})
	_, err := records.Migrate(nil, nil, a.posRec, nil, records.Legacy{Positions: old})
	must(t, err)
	if s := a.pos.Spots()["k1"]; s.X != 9000 {
		t.Errorf("k1 dragged to 9000 in positions.json is at %v after the import", s)
	}
}

func struct2(name string) controller.ProjectChange { return controller.ProjectChange{Name: &name} }
