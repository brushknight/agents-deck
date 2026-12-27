package records_test

import (
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// wall is a machine's wall clock, stepped by the test.
type wall struct {
	mu sync.Mutex
	t  time.Time
}

func (w *wall) now() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.t }
func (w *wall) step(d time.Duration) {
	w.mu.Lock()
	w.t = w.t.Add(d)
	w.mu.Unlock()
}

// dirs is project.Machine for tests: every full path is a folder, every
// account is there.
type dirs struct{}

func (dirs) Expand(p string) string      { return p }
func (dirs) IsDir(p string) bool         { return filepath.IsAbs(p) }
func (dirs) HasAccount(name string) bool { return true }

// machine is one deck: its feed and the records on it.
type machine struct {
	name      string
	w         *wall
	f         *feed.Service
	projects  *records.Projects
	book      *projectsvc.Book
	links     *links.Book
	linksRec  *records.Links
	pos       *agentmap.Positions
	posRec    *records.Positions
	settings  *records.Settings
	watch     *records.Watch
	otherName string
}

var start = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

// newMachine is a deck called name in a workspace with one other machine,
// other: its agents show here as <id>@<other's first letter>.
func newMachine(t *testing.T, name, other string) *machine {
	t.Helper()
	return newMachineWith(t, name, other, nil)
}

// newMachineWith is newMachine, with first run on the feed before the
// records are made on it (hooks that go before theirs).
func newMachineWith(t *testing.T, name, other string, first func(*machine)) *machine {
	t.Helper()
	m := &machine{name: name, otherName: other, w: &wall{t: start}}
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(db, clock.New(name, m.w.now), m.w.now)
	if err != nil {
		t.Fatal(err)
	}
	sealed(f, name)
	t.Cleanup(func() { _ = f.Close() })
	m.f = f
	if first != nil {
		first(m)
	}
	ids := records.MachineIDs{Me: name, Tags: func() map[string]string { return map[string]string{other: other[:1]} }}
	m.projects = records.NewProjects(f, name, m.w.now)
	m.book = projectsvc.NewBook(m.projects, dirs{}, nil)
	if m.links, m.linksRec, err = records.OpenLinks(f, ids); err != nil {
		t.Fatal(err)
	}
	if m.pos, m.posRec, err = records.OpenPositions(f, ids, nil); err != nil {
		t.Fatal(err)
	}
	m.settings = records.NewSettings(f)
	m.watch = records.NewWatch(f, m.projects, m.linksRec, m.posRec)
	return m
}

// send pushes from's feed to to until to has it all, as the link does.
func send(t *testing.T, from, to *machine) {
	t.Helper()
	for range 100 {
		b, err := from.f.Next(to.name)
		if err != nil {
			t.Fatal(err)
		}
		have, err := to.f.Apply(from.name, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := from.f.Ack(to.name, b.Epoch, have); err != nil {
			t.Fatal(err)
		}
		if len(b.Entries) == 0 {
			return
		}
	}
	t.Fatal("still sending after 100 batches")
}

// sync is the link both ways, then each machine reloads what changed
// (settling projects with the same name writes, so once more).
func sync2(t *testing.T, a, b *machine) {
	t.Helper()
	for range 3 {
		send(t, a, b)
		send(t, b, a)
		a.watch.Once()
		b.watch.Once()
	}
}

// controllerChange is MCP's change of folders: these added, those removed.
func controllerChange(add, remove []string) controller.ProjectChange {
	return controller.ProjectChange{AddFolders: add, RemoveFolders: remove}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func find(t *testing.T, m *machine, name string) project.Project {
	t.Helper()
	list := m.book.List()
	i := project.Find(list, name)
	if i < 0 {
		t.Fatalf("%s: no project %s in %+v", m.name, name, list)
	}
	return list[i]
}

func TestProjectMadeOnOneMachineShowsOnTheOther(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	p, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}, Tool: "codex", Tags: []string{"Web"}})
	must(t, err)
	sync2(t, a, b)

	got := find(t, b, "shop")
	if got.ID != p.ID || got.Tool != "codex" || !slices.Equal(got.Tags, []string{"web"}) {
		t.Fatalf("on attic: %+v, want studio's %+v", got, p)
	}
	if len(got.Folders) != 0 || !slices.Equal(got.Elsewhere, []project.Folder{{Machine: "studio", Folder: "/src/shop"}}) {
		t.Fatalf("on attic: folders %v elsewhere %v, want none here and studio's", got.Folders, got.Elsewhere)
	}

	must(t, a.book.Remove("shop"))
	sync2(t, a, b)
	if l := b.book.List(); len(l) != 0 {
		t.Fatalf("removed on studio, still on attic: %+v", l)
	}
}

func TestProjectSpansTwoMachinesWithAFolderOnEach(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop", "/src/shop-api"}})
	must(t, err)
	sync2(t, a, b)

	// attic adds its own folder; studio's stay as they are.
	_, err = b.book.ChangeProject("shop", controllerChange([]string{"/srv/shop"}, nil))
	must(t, err)
	sync2(t, a, b)

	onA, onB := find(t, a, "shop"), find(t, b, "shop")
	if !slices.Equal(onA.Folders, []string{"/src/shop", "/src/shop-api"}) || !slices.Equal(onA.Elsewhere, []project.Folder{{Machine: "attic", Folder: "/srv/shop"}}) {
		t.Fatalf("studio: %v elsewhere %v", onA.Folders, onA.Elsewhere)
	}
	if !slices.Equal(onB.Folders, []string{"/srv/shop"}) || onB.Folder != "/srv/shop" || len(onB.Elsewhere) != 2 {
		t.Fatalf("attic: %v (%s) elsewhere %v", onB.Folders, onB.Folder, onB.Elsewhere)
	}

	// The page saves the whole project, without the other machine's
	// folders: they stay. Reordering this machine's folders sticks.
	_, err = a.book.Edit("shop", func(p *project.Project) error {
		*p = project.Project{Name: "shop", Folders: []string{"/src/shop-api", "/src/shop"}}
		return nil
	})
	must(t, err)
	sync2(t, a, b)
	onA, onB = find(t, a, "shop"), find(t, b, "shop")
	if !slices.Equal(onA.Folders, []string{"/src/shop-api", "/src/shop"}) || len(onA.Elsewhere) != 1 {
		t.Fatalf("studio after a page save: %v elsewhere %v", onA.Folders, onA.Elsewhere)
	}
	if !slices.Equal(onB.Folders, []string{"/srv/shop"}) {
		t.Fatalf("attic's folder after studio's save: %v", onB.Folders)
	}

	// attic removes its last folder: the project stays, with studio's.
	_, err = b.book.ChangeProject("shop", controllerChange(nil, []string{"/srv/shop"}))
	must(t, err)
	sync2(t, a, b)
	if onB = find(t, b, "shop"); len(onB.Folders) != 0 || len(onB.Elsewhere) != 2 {
		t.Fatalf("attic without a folder: %v elsewhere %v", onB.Folders, onB.Elsewhere)
	}
	if onA = find(t, a, "shop"); len(onA.Elsewhere) != 0 {
		t.Fatalf("studio still sees attic's folder: %v", onA.Elsewhere)
	}
	// A folder belongs to one project on its machine, not across machines.
	_, err = b.book.Add(project.Project{Name: "other", Folders: []string{"/src/shop"}})
	must(t, err)
}

func TestConcurrentProjectEditsConverge(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	sync2(t, a, b)

	// Apart: studio renames it, attic picks a tool and adds a tag and a
	// folder; both change the account, attic later.
	a.w.step(time.Second)
	_, err = a.book.Edit("shop", func(p *project.Project) error { p.Name = "store"; p.Account = "work"; return nil })
	must(t, err)
	b.w.step(2 * time.Second)
	_, err = b.book.Edit("shop", func(p *project.Project) error {
		p.Tool, p.Account = "claude", "personal"
		p.Tags = append(p.Tags, "ios")
		p.Folders = append(p.Folders, "/srv/shop")
		return nil
	})
	must(t, err)
	sync2(t, a, b)

	for _, m := range []*machine{a, b} {
		p := find(t, m, "store")
		if p.Tool != "claude" || p.Account != "personal" || !slices.Equal(p.Tags, []string{"ios"}) {
			t.Fatalf("%s: %+v, want both edits, attic's account", m.name, p)
		}
		if len(p.Folders)+len(p.Elsewhere) != 2 {
			t.Fatalf("%s: folders %v elsewhere %v", m.name, p.Folders, p.Elsewhere)
		}
	}
	if la, lb := a.book.List(), b.book.List(); len(la) != 1 || len(lb) != 1 {
		t.Fatalf("lists: %+v / %+v", la, lb)
	}
}

func TestSameNameMadeOnBothMachinesBecomesOne(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	pa, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}})
	must(t, err)
	b.w.step(time.Second)
	pb, err := b.book.Add(project.Project{Name: "Shop", Folders: []string{"/srv/shop"}, Tool: "codex"})
	must(t, err)
	sync2(t, a, b)

	for _, m := range []*machine{a, b} {
		list := m.book.List()
		if len(list) != 1 {
			t.Fatalf("%s: %d projects, want one: %+v", m.name, len(list), list)
		}
		p := list[0]
		if p.ID != pa.ID || p.Name != "shop" || p.Tool != "codex" || !slices.Equal(p.Aliases, []string{pb.ID}) {
			t.Fatalf("%s: %+v, want studio's (made first) with attic's tool and id as an alias", m.name, p)
		}
		if len(p.Folders) != 1 || len(p.Elsewhere) != 1 {
			t.Fatalf("%s: folders %v elsewhere %v", m.name, p.Folders, p.Elsewhere)
		}
		if project.Find(list, pb.ID) != 0 {
			t.Fatalf("%s: attic's old id doesn't find the project", m.name)
		}
	}
	// attic's folder came in through the alias; removing it there works.
	_, err = b.book.ChangeProject("shop", controllerChange(nil, []string{"/srv/shop"}))
	must(t, err)
	sync2(t, a, b)
	if p := find(t, a, "shop"); len(p.Elsewhere) != 0 {
		t.Fatalf("attic's folder still on studio: %v", p.Elsewhere)
	}
}

func TestMigrationRunsOnceAndTwoMachinesConverge(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	legacyA := records.Legacy{
		Projects: []project.Project{
			{ID: "p00000001", Name: "shop", Folders: []string{"/src/shop"}, Tool: "claude"},
			{ID: "p00000002", Name: "blog", Folder: "/src/blog"}, // an older version's one folder
		},
		Links:     []links.Pair{{"k1", "k2"}, {"k1", "m9@a"}},
		Positions: []byte(`{"version": 1, "zoom": 0.5, "center": {"x": 10, "y": 0}, "agents": {"k1": {"x": 120, "y": 0}, "k2": {"x": 240, "y": 0, "hand": true}}}`),
		OnAway:    "nothing",
	}
	legacyB := records.Legacy{
		Projects: []project.Project{{ID: "p0000000b", Name: "Shop", Folders: []string{"/srv/shop"}, Tags: []string{"web"}}},
		Links:    []links.Pair{{"m9", "k1@s"}}, // the same link as studio's, from attic's side
	}
	imported := func(m *machine, in records.Legacy) records.Imported {
		t.Helper()
		out, err := records.Migrate(m.projects, m.linksRec, m.posRec, m.settings, in)
		must(t, err)
		return out
	}
	if out := imported(a, legacyA); out.Projects != 2 || out.Links != 2 || out.Spots != 2 || !out.OnAway {
		t.Fatalf("studio brought in %+v", out)
	}
	b.w.step(time.Second)
	if out := imported(b, legacyB); out.Projects != 1 || out.Links != 1 {
		t.Fatalf("attic brought in %+v", out)
	}
	// Again (feed-import.json lost, say): nothing comes in twice.
	if out := imported(a, legacyA); out != (records.Imported{}) {
		t.Fatalf("studio again: %+v, want nothing", out)
	}
	sync2(t, a, b)

	for _, m := range []*machine{a, b} {
		list := m.book.List()
		if len(list) != 2 {
			t.Fatalf("%s: %+v, want shop and blog", m.name, list)
		}
		shop := find(t, m, "shop")
		if shop.ID != "p00000001" || len(shop.Folders)+len(shop.Elsewhere) != 2 || !slices.Equal(shop.Tags, []string{"web"}) ||
			project.Find(list, "p0000000b") < 0 {
			t.Fatalf("%s: %+v", m.name, shop)
		}
		if blog := find(t, m, "blog"); len(blog.Folders)+len(blog.Elsewhere) != 1 {
			t.Fatalf("%s: blog %+v", m.name, blog)
		}
		if m.settings.OnAway() != "nothing" {
			t.Fatalf("%s: onAway %q", m.name, m.settings.OnAway())
		}
	}
	if got := a.links.All(); !slices.Equal(got, []links.Pair{{"k1", "k2"}, {"k1", "m9@a"}}) {
		t.Fatalf("studio's links: %v", got)
	}
	if got := b.links.All(); !slices.Equal(got, []links.Pair{{"k1@s", "k2@s"}, {"k1@s", "m9"}}) {
		t.Fatalf("attic's links: %v", got)
	}
	if s := b.pos.Spots(); s["k2@s"] != (agentmap.Spot{X: 240, Y: 0, Hand: true}) || len(s) != 2 {
		t.Fatalf("attic's map: %v", s)
	}

	// attic migrating after it has studio's projects joins them straight away.
	c := newMachine(t, "cellar", "studio")
	send(t, a, c)
	c.watch.Once()
	out := imported(c, records.Legacy{Projects: []project.Project{{ID: "p0000000c", Name: "SHOP", Folders: []string{"/home/shop"}}}})
	if out.Projects != 0 || out.Merged != 1 || out.Folders != 1 {
		t.Fatalf("cellar brought in %+v, want one merged", out)
	}
	if p := find(t, c, "p0000000c"); p.ID != "p00000001" || !slices.Equal(p.Folders, []string{"/home/shop"}) {
		t.Fatalf("cellar: %+v", p)
	}
}

func TestLinksAndMapSyncBothWays(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.links.Link("k1", "m2@a")
	must(t, err)
	must(t, a.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k1": {X: 360, Y: 120}}}, nil))
	sync2(t, a, b)
	if got := b.links.All(); !slices.Equal(got, []links.Pair{{"k1@s", "m2"}}) {
		t.Fatalf("attic's links: %v", got)
	}
	if s := b.pos.Spots()["k1@s"]; s != a.pos.Spots()["k1"] || !s.Hand {
		t.Fatalf("attic's spot for studio's k1: %+v, studio's %+v", s, a.pos.Spots()["k1"])
	}

	// Apart: attic drops the link and moves the tile; studio links another
	// pair and moves the same tile earlier. Both links' fates and the
	// later move win on both.
	a.w.step(time.Second)
	_, err = a.links.Link("k1", "k3")
	must(t, err)
	must(t, a.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k1": {X: 0, Y: 0}}}, nil))
	b.w.step(2 * time.Second)
	_, err = b.links.Unlink("k1@s", "m2")
	must(t, err)
	must(t, b.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k1@s": {X: 600, Y: 240}}}, nil))
	moved := b.pos.Spots()["k1@s"]
	sync2(t, a, b)
	if got := a.links.All(); !slices.Equal(got, []links.Pair{{"k1", "k3"}}) {
		t.Fatalf("studio's links: %v", got)
	}
	if got := b.links.All(); !slices.Equal(got, []links.Pair{{"k1@s", "k3@s"}}) {
		t.Fatalf("attic's links: %v", got)
	}
	if sa, sb := a.pos.Spots()["k1"], b.pos.Spots()["k1@s"]; sa != moved || sb != moved {
		t.Fatalf("the tile: studio %+v, attic %+v, want attic's later move", sa, sb)
	}

	// An agent removed on its machine takes its links and spot with it.
	_, err = a.links.Drop("k1")
	must(t, err)
	a.pos.Remove("k1")
	sync2(t, a, b)
	if got := b.links.All(); len(got) != 0 {
		t.Fatalf("attic's links after k1 went: %v", got)
	}
	if _, ok := b.pos.Spots()["k1@s"]; ok {
		t.Fatal("attic still has the spot of studio's removed agent")
	}
}

func TestLinksOfAMachineNotKnownYetStay(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	// studio's link to an agent of cellar, a machine attic hasn't met.
	must(t, a.f.Do(feed.AddOp(records.CollLinks, "pairs", "k1@studio x9@cellar")))
	sync2(t, a, b)
	_, err := b.links.Link("m2", "k1@s") // attic saves its book, without cellar's link
	must(t, err)
	sync2(t, a, b)
	elems, err := a.f.Members(records.CollLinks, "pairs")
	must(t, err)
	if !slices.Contains(elems, "k1@studio x9@cellar") || len(elems) != 2 {
		t.Fatalf("on the feed: %v, want cellar's link kept", elems)
	}
}

func TestWorkspaceSettingSyncs(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	if b.settings.OnAway() != "" {
		t.Fatal("onAway set before anyone set it")
	}
	must(t, a.settings.SetOnAway("nothing"))
	if err := a.settings.SetOnAway("sometimes"); err != records.ErrOnAway {
		t.Fatalf("a bad onAway: %v", err)
	}
	sync2(t, a, b)
	if b.settings.OnAway() != "nothing" {
		t.Fatalf("attic's onAway: %q", b.settings.OnAway())
	}
}

func TestMachineIDs(t *testing.T) {
	ids := records.MachineIDs{Me: "studio", Tags: func() map[string]string { return map[string]string{"attic": "a", "annex": "an"} }}
	for local, global := range map[string]string{"k1": "k1@studio", "k1@a": "k1@attic", "k1@an": "k1@annex"} {
		if g, ok := ids.Global(local); !ok || g != global {
			t.Errorf("Global(%s) = %s %v, want %s", local, g, ok, global)
		}
		if l, ok := ids.Local(global); !ok || l != local {
			t.Errorf("Local(%s) = %s %v, want %s", global, l, ok, local)
		}
	}
	if _, ok := ids.Global("k1@z"); ok {
		t.Error("an unknown tag turned")
	}
	if _, ok := ids.Local("k1@cellar"); ok {
		t.Error("an unknown machine turned")
	}
}

// When its feed starts empty because it left a workspace or was removed,
// a machine keeps its own part: projects with a folder on it, and the
// links and spots of its own agents. In the workspace it joins next, a
// project with the same name joins the one there.
func TestOwnRecordsCarriedAcrossALeave(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}, Tags: []string{"web"}})
	must(t, err)
	_, err = b.book.Add(project.Project{Name: "attic only", Folders: []string{"/srv/x"}})
	must(t, err)
	_, err = a.links.Link("k1", "k2")
	must(t, err)
	_, err = a.links.Link("k1", "m9@a")
	must(t, err)
	must(t, a.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k1": {X: 120, Y: 0}, "m9@a": {X: 240, Y: 0}}}, nil))
	sync2(t, a, b)
	if len(a.book.List()) != 2 {
		t.Fatalf("studio before: %+v", a.book.List())
	}

	must(t, a.f.Reset(feed.ResetRemoved))
	a.watch.Once()
	list := a.book.List()
	if len(list) != 1 || list[0].Name != "shop" || !slices.Equal(list[0].Tags, []string{"web"}) || !slices.Equal(list[0].Folders, []string{"/src/shop"}) {
		t.Fatalf("studio after its feed started empty: %+v", list)
	}
	if got := a.links.All(); !slices.Equal(got, []links.Pair{{"k1", "k2"}}) {
		t.Fatalf("studio's links: %v", got)
	}
	if s := a.pos.Spots(); len(s) != 1 || s["k1"].X == 0 {
		t.Fatalf("studio's map: %v", s)
	}

	// It joins a workspace that has a project called shop too.
	c := newMachine(t, "cellar", "studio")
	_, err = c.book.Add(project.Project{Name: "Shop", Folders: []string{"/home/shop"}})
	must(t, err)
	sync2(t, a, c)
	for _, m := range []*machine{a, c} {
		if l := m.book.List(); len(l) != 1 || len(l[0].Folders)+len(l[0].Elsewhere) != 2 {
			t.Fatalf("%s: %+v", m.name, l)
		}
	}
}

// This machine's folders count only while they are folders here: one
// that isn't (gone, or not a full path) isn't shown, so no agent starts
// there, and stays on the feed for when it is back.
func TestFolderNotOnThisComputerIsntShown(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	_, err := a.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop", "/src/gone"}})
	must(t, err)
	must(t, a.f.Do(feed.AddOp(records.CollProjects, find(t, a, "shop").ID+"/folders", "studio:relative/dir")))
	a.projects.IsDir = func(p string) bool { return p != "/src/gone" }
	a.watch.Once()
	if p := find(t, a, "shop"); !slices.Equal(p.Folders, []string{"/src/shop"}) {
		t.Fatalf("folders shown: %v", p.Folders)
	}
	a.projects.IsDir = nil
	_, err = a.book.Edit("shop", func(p *project.Project) error { p.Hat = nil; return nil })
	must(t, err)
	if p := find(t, a, "shop"); !slices.Equal(p.Folders, []string{"/src/shop", "/src/gone"}) {
		t.Fatalf("folders once /src/gone is back: %v", p.Folders)
	}
}

// A machine met between a load of the links and a save doesn't make its
// links look removed: the save turns ids with the view the book was
// loaded with.
func TestLinksSavedWithTheMachinesTheyWereLoadedWith(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	must(t, a.f.Do(feed.AddOp(records.CollLinks, "pairs", "k1@studio x9@cellar")))
	tags := map[string]string{}
	var mu sync.Mutex
	ids := records.MachineIDs{Me: "studio", Tags: func() map[string]string { mu.Lock(); defer mu.Unlock(); return maps.Clone(tags) }}
	book, _, err := records.OpenLinks(a.f, ids)
	must(t, err)
	mu.Lock()
	tags["cellar"] = "c" // met now; the book hasn't reloaded yet
	mu.Unlock()
	_, err = book.Link("k1", "k2")
	must(t, err)
	elems, err := a.f.Members(records.CollLinks, "pairs")
	must(t, err)
	if !slices.Contains(elems, "k1@studio x9@cellar") {
		t.Fatalf("cellar's link went: %v", elems)
	}
}
