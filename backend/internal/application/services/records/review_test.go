package records_test

import (
	"path/filepath"

	"encoding/json"
	"fmt"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"slices"
	"sync"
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
	must(t, b.f.Reset(feed.ResetLeft))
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
	must(t, b.f.Reset(feed.ResetStale)) // attic's copy is refused (410) and starts over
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
	must(t, a.f.Reset(feed.ResetLeft))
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

// A deliberate rename (machineName in config.json) moves this machine's
// own folders, links and tiles to the new name (records.Rename, run on the
// new name's clock at the next start): its projects keep their folders
// here. What another machine added under the old name stays.
func TestRenameKeepsOwnFolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), feeddb.File)
	w := &wall{t: start}
	open := func(name string) *feed.Service {
		db, err := feeddb.Open(path)
		must(t, err)
		f, err := feed.New(db, clock.New(name, w.now), w.now)
		must(t, err)
		sealed(f, name)
		return f
	}
	f := open("studio")
	p := records.NewProjects(f, "studio", w.now)
	book := projectsvc.NewBook(p, dirs{}, nil)
	_, err := book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop", "/src/shop/web"}})
	must(t, err)
	must(t, f.Do(feed.AddOp(records.CollLinks, "pairs", "k1@studio k2@studio"),
		feed.AddOp(records.CollLinks, "pairs", "k1@studio x9@attic"),
		feed.PutOp(records.CollMap, "spot/k1@studio", agentmap.Spot{X: 40, Y: 80, Hand: true})))
	must(t, f.Close())

	f = open("studio-mini")
	t.Cleanup(func() { _ = f.Close() })
	out, err := records.Rename(f, []string{"studio"}, "studio-mini")
	must(t, err)
	if out.Folders != 2 || out.Links != 2 || out.Spots != 1 {
		t.Errorf("moved: %+v", out)
	}
	list := records.NewProjects(f, "studio-mini", w.now).List()
	if len(list) != 1 || !slices.Equal(list[0].Folders, []string{"/src/shop", "/src/shop/web"}) || len(list[0].Elsewhere) != 0 {
		t.Errorf("after renaming the machine, shop: %+v", list)
	}
	pairs, err := f.Members(records.CollLinks, "pairs")
	must(t, err)
	slices.Sort(pairs)
	if !slices.Equal(pairs, []string{"k1@studio-mini k2@studio-mini", "k1@studio-mini x9@attic"}) {
		t.Errorf("links: %v", pairs)
	}
	var s agentmap.Spot
	if ok, _ := f.Get(records.CollMap, "spot/k1@studio-mini", &s); !ok || s.X != 40 || !s.Hand {
		t.Errorf("tile: %v %+v", ok, s)
	}
	if again, _ := records.Rename(f, []string{"studio"}, "studio-mini"); again != (records.Renamed{}) {
		t.Errorf("a second rename moved %+v", again)
	}
}

// A reset doesn't lose this machine's own projects and links when the
// Watch reloads in the middle of it (a batch had just come in, so the
// records are dirty): what is carried is read before the feed is emptied
// (OnBeforeReset), and no reader sees the empty feed before it is back
// (OnReset). The Watch goroutine is played by a reload started from an
// OnReset hook added before the Watch's, which waits until the hooks ran.
func TestResetWindowKeepsOwnRecords(t *testing.T) {
	var reloads sync.WaitGroup
	a := newMachineWith(t, "studio", "attic", func(m *machine) {
		m.f.OnReset(func(feed.ResetReason) {
			reloads.Add(1)
			go func() { defer reloads.Done(); m.watch.Once() }()
		})
	})
	b := newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	_, err = a.links.Link("k1", "k2")
	must(t, err)
	sync2(t, a, b)
	// attic changes something; studio takes it in, its Watch not run yet.
	_, err = b.book.Add(project.Project{Name: "other", Folders: []string{"/srv/o"}})
	must(t, err)
	send(t, b, a)
	must(t, a.f.Reset(feed.ResetRemoved))
	reloads.Wait()
	a.watch.Once()
	if i := project.Find(a.book.List(), "shop"); i < 0 {
		t.Errorf("studio's own project shop is gone after it was removed: %+v", a.book.List())
	}
	if i := project.Find(a.book.List(), "other"); i >= 0 {
		t.Errorf("attic's project other came along: %+v", a.book.List())
	}
	if len(a.links.All()) == 0 {
		t.Errorf("studio's own link k1-k2 is gone")
	}
}

// An edit that read the feed before a reset and writes during it (its Do
// waited for the reset to empty the feed) isn't undone by the records the
// reset puts back: a project removed then stays removed.
func TestEditDuringAResetStays(t *testing.T) {
	read := make(chan struct{})
	done := make(chan error, 1)
	a := newMachineWith(t, "studio", "attic", func(m *machine) {
		m.f.OnBeforeReset(func(feed.ResetReason) {
			go func() {
				done <- m.projects.Edit(func(l []project.Project) ([]project.Project, error) {
					close(read)
					return slices.DeleteFunc(l, func(q project.Project) bool { return q.Name == "shop" }), nil
				})
			}()
			<-read // the edit has read; its Do now waits for the write lock
		})
	})
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	_, err = a.book.Add(project.Project{Name: "blog", Folders: []string{"/src/blog"}})
	must(t, err)
	must(t, a.f.Reset(feed.ResetLeft))
	must(t, <-done)
	a.watch.Once()
	list := a.book.List()
	if i := project.Find(list, "shop"); i >= 0 {
		t.Errorf("shop, removed while the feed was reset (the remove answered ok), is back: %+v", list[i])
	}
	if i := project.Find(list, "blog"); i < 0 {
		t.Errorf("blog, carried across the reset, is gone: %+v", list)
	}
}

// A rename whose new name wasn't kept (alpha to bravo moved the records,
// then machine.json wasn't written), then another (to charlie): moving
// from every name the machine may have had brings them all along.
func TestRenameChainAfterALostPin(t *testing.T) {
	path := filepath.Join(t.TempDir(), feeddb.File)
	w := &wall{t: start}
	open := func(name string) *feed.Service {
		db, err := feeddb.Open(path)
		must(t, err)
		f, err := feed.New(db, clock.New(name, w.now), w.now)
		must(t, err)
		sealed(f, name)
		return f
	}
	f := open("alpha")
	must(t, f.Do(feed.PutOp(records.CollProjects, "p1/name", "shop"), feed.AddOp(records.CollProjects, "p1/folders", "alpha:/src/shop")))
	must(t, f.Close())
	f = open("bravo")
	_, err := records.Rename(f, []string{"alpha"}, "bravo") // the name isn't kept after this
	must(t, err)
	must(t, f.Close())
	f = open("charlie")
	t.Cleanup(func() { _ = f.Close() })
	_, err = records.Rename(f, []string{"alpha", "bravo"}, "charlie") // machine.json said alpha, renaming to bravo
	must(t, err)
	l := records.NewProjects(f, "charlie", w.now).List()
	if len(l) != 1 || !slices.Equal(l[0].Folders, []string{"/src/shop"}) || len(l[0].Elsewhere) != 0 {
		t.Errorf("after alpha->bravo (name not kept) then ->charlie, shop: %+v", l)
	}
}
