package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// On the first start with a feed, projects.json, links.json,
// positions.json and config.json's onAway come onto the feed once; the
// files stay byte for byte as they were, and a second start brings in
// nothing (feed-import.json), nor does one that lost feed-import.json.
func TestMigrateOnceKeepsTheFiles(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	shop, blog := t.TempDir(), t.TempDir() // folders on this computer
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	old := map[string]string{
		paths.Projects():  `{"projects": [{"id": "p00000001", "name": "shop", "folders": [` + q(shop) + `], "folder": ` + q(shop) + `}, {"name": "blog", "folder": ` + q(blog) + `}]}`,
		paths.Links():     `{"version": 1, "links": [["k3f9a2", "m7q2xd"]]}`,
		paths.Positions(): `{"version": 1, "zoom": 1, "center": {"x": 0, "y": 0}, "agents": {"k3f9a2": {"x": 12, "y": 12}}}`,
	}
	for path, body := range old {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *RecordsModule {
		m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
		if m.Feed == nil {
			t.Fatal("no feed")
		}
		t.Cleanup(m.close)
		m.openLinks()
		m.openPositions()
		m.migrate(func() string { return "nothing" })
		return m
	}
	m := start()
	list := m.Projects.List()
	if len(list) != 2 || list[0].ID != "p00000001" || list[1].Name != "blog" || list[1].ID != legacyID("Blog ") || !slices.Equal(list[1].Folders, []string{blog}) {
		t.Fatalf("projects on the feed: %+v", list)
	}
	if ps, _ := m.Feed.Members("link", "pairs"); !slices.Equal(ps, []string{"k3f9a2@studio m7q2xd@studio"}) {
		t.Fatalf("links on the feed: %v", ps)
	}
	if v := m.Settings.OnAway(); v != "nothing" {
		t.Fatalf("onAway on the feed: %q", v)
	}
	var marker feedImport
	raw, err := os.ReadFile(paths.FeedImport())
	if err != nil || json.Unmarshal(raw, &marker) != nil || marker.Imported.Projects != 2 || marker.Imported.Spots != 1 {
		t.Fatalf("feed-import.json: %s %v", raw, err)
	}
	for path, body := range old {
		if b, _ := os.ReadFile(path); string(b) != body {
			t.Errorf("%s changed: %s", path, b)
		}
	}
	m.close()

	// The deck now writes the feed, never the files.
	m = start()
	b := m.openLinks()
	if _, err := b.Link("k3f9a2", "z1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(paths.Links()); string(got) != old[paths.Links()] {
		t.Errorf("links.json written after the import: %s", got)
	}
	if len(m.Projects.List()) != 2 {
		t.Fatalf("a second start: %+v", m.Projects.List())
	}
	m.close()

	// feed-import.json lost: brought in again, nothing twice.
	if err := os.Remove(paths.FeedImport()); err != nil {
		t.Fatal(err)
	}
	m = start()
	raw, _ = os.ReadFile(paths.FeedImport())
	_ = json.Unmarshal(raw, &marker)
	if marker.Imported.Projects != 0 || marker.Imported.Links != 0 || marker.Imported.Spots != 0 || len(m.Projects.List()) != 2 {
		t.Fatalf("again: %+v, %d projects", marker.Imported, len(m.Projects.List()))
	}
	if got := m.openLinks().All(); !slices.Equal(got, []links.Pair{{"k3f9a2", "m7q2xd"}, {"k3f9a2", "z1"}}) {
		t.Fatalf("links: %v", got)
	}
}

// A demo deck has no feed: its projects, links and map stay in memory or
// its files, as before.
func TestDemoHasNoFeed(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	m := NewRecordsModule(RecordsDeps{Demo: true})
	if m.Feed != nil || m.openLinks() != nil || m.openPositions() != nil {
		t.Fatal("a demo deck opened the shared feed")
	}
	if _, err := os.Stat(paths.Data() + "/feed.db"); !os.IsNotExist(err) {
		t.Fatalf("a demo deck made feed.db: %v", err)
	}
}

// The machine's name is kept from its first start with the feed: a host
// name that changes by itself (studio to studio-2) doesn't rename it; a
// name set in config.json does, once its records moved (keepName).
func TestMachineNameIsPinned(t *testing.T) {
	pin := t.TempDir() + "/machine.json"
	if got, from, _ := pinName("", "studio.local", pin); got != "studio" || from != nil {
		t.Fatalf("first start: %q %v", got, from)
	}
	if got, from, _ := pinName("", "studio-2.local", pin); got != "studio" || from != nil {
		t.Fatalf("after the host name changed: %q %v, want studio", got, from)
	}
	if got, from, _ := pinName("attic", "studio-2.local", pin); got != "attic" || !slices.Equal(from, []string{"studio"}) {
		t.Fatalf("set in config.json: %q, from %v", got, from)
	}
	keepName(pin, pinFile{Name: "attic"}) // the rename finished
	if got, from, _ := pinName("", "studio-2.local", pin); got != "attic" || from != nil {
		t.Fatalf("after config.json's name went: %q %v, want attic", got, from)
	}
	// A rename begun (the records moved) whose name wasn't kept, then
	// another name asked for: the records may be under every one of them.
	keepName(pin, pinFile{Name: "attic", Renaming: "loft", From: []string{"studio"}})
	if got, from, _ := pinName("cellar", "", pin); got != "cellar" || !slices.Equal(from, []string{"attic", "loft", "studio"}) {
		t.Fatalf("after a rename not finished: %q, from %v", got, from)
	}
}

// Renaming the machine in config.json moves its folders, links and tiles
// on the feed to the new name at the next start.
func TestRenameMovesOwnRecords(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	shop := t.TempDir()
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	b := m.openLinks()
	if err := m.Projects.Edit(func(list []project.Project) ([]project.Project, error) {
		return append(list, project.Project{ID: "p00000001", Name: "shop", Folders: []string{shop}}), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Link("k3f9a2", "m7q2xd"); err != nil {
		t.Fatal(err)
	}
	m.close()

	m = NewRecordsModule(RecordsDeps{MachineName: "studio-mini"})
	t.Cleanup(m.close)
	if l := m.Projects.List(); len(l) != 1 || !slices.Equal(l[0].Folders, []string{shop}) || len(l[0].Elsewhere) != 0 {
		t.Fatalf("after the rename: %+v", l)
	}
	if ps, _ := m.Feed.Members("link", "pairs"); !slices.Equal(ps, []string{"k3f9a2@studio-mini m7q2xd@studio-mini"}) {
		t.Fatalf("links: %v", ps)
	}
	if got, from, _ := pinName("studio-mini", "", paths.MachineName()); got != "studio-mini" || from != nil {
		t.Fatalf("name kept: %q, from %v", got, from)
	}
	m.close()

	// studio-mini to loft moves the records, then machine.json isn't
	// written (put back as it was while the move was under way); the next
	// start asks for cellar.
	m = NewRecordsModule(RecordsDeps{MachineName: "loft"})
	m.close()
	keepName(paths.MachineName(), pinFile{Name: "studio-mini", Renaming: "loft", From: []string{"studio"}})
	m = NewRecordsModule(RecordsDeps{MachineName: "cellar"})
	t.Cleanup(m.close)
	if l := m.Projects.List(); len(l) != 1 || !slices.Equal(l[0].Folders, []string{shop}) {
		t.Fatalf("after loft (name not kept), then cellar: %+v", l)
	}
	if ps, _ := m.Feed.Members("link", "pairs"); !slices.Equal(ps, []string{"k3f9a2@cellar m7q2xd@cellar"}) {
		t.Fatalf("links: %v", ps)
	}
}

// When feed.db can't be opened after the records went onto it, the deck
// shows the old files but changes none of them, and says why.
func TestFeedThatWontOpenRefusesChanges(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	links0 := `{"version": 1, "links": [["k3f9a2", "m7q2xd"]]}`
	projects0 := `{"projects": [{"name": "blog", "folder": "/src/blog"}]}` // no id: an older version's
	for path, body := range map[string]string{paths.Links(): links0, paths.FeedImport(): `{"version": 1}`, paths.Projects(): projects0} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(paths.Data(), feeddb.File), 0o700); err != nil { // not a database
		t.Fatal(err)
	}
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	if m.Feed != nil || m.Problem == "" {
		t.Fatalf("feed %v, problem %q", m.Feed, m.Problem)
	}
	b := m.openLinks()
	if got := b.All(); !slices.Equal(got, []links.Pair{{"k3f9a2", "m7q2xd"}}) {
		t.Fatalf("links shown: %v", got)
	}
	if _, err := b.Link("k3f9a2", "z1"); err == nil {
		t.Fatal("a link was made while the feed can't be opened")
	}
	if got, _ := os.ReadFile(paths.Links()); string(got) != links0 {
		t.Errorf("links.json written: %s", got)
	}
	if err := m.openPositions().Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k3f9a2": {X: 10}}}, nil); err == nil {
		t.Error("a tile was moved while the feed can't be opened")
	}
	if _, err := os.Stat(paths.Positions()); !os.IsNotExist(err) {
		t.Errorf("positions.json written: %v", err)
	}
	adm := &admin.Admin{DataDir: paths.Data()}
	m.admin(adm)
	if adm.FeedProblem != m.Problem || adm.ProjectStore != nil {
		t.Fatalf("admin: problem %q, store %v", adm.FeedProblem, adm.ProjectStore)
	}
	if l := adm.Projects(); len(l) != 1 || l[0].Name != "blog" || l[0].ID == "" {
		t.Errorf("projects shown: %+v", l)
	}
	if _, err := adm.MCPProjects().Add(project.Project{Name: "shop", Folders: []string{t.TempDir()}}); err == nil {
		t.Error("a project was added while the feed can't be opened")
	}
	if got, _ := os.ReadFile(paths.Projects()); string(got) != projects0 {
		t.Errorf("projects.json written: %s", got)
	}
}

// Without positions.json, map-views.json (the map's older file) comes in;
// a broken projects.json is named in feed-import.json.
func TestMigrateOlderMapAndBrokenProjects(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		paths.MapViews(): `{"views": {"Desk": {"zoom": 2, "center": {"x": 5, "y": 5}, "nodes": {"k3f9a2": {"x": 40, "y": 80, "hand": true}}}}}`,
		paths.Projects(): `{"projects": [`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	pos := m.openPositions()
	m.openLinks()
	m.migrate(nil)
	if s := pos.Spots()["k3f9a2"]; s.X != 40 || !s.Hand {
		t.Fatalf("spot from map-views.json: %+v", s)
	}
	var marker feedImport
	raw, _ := os.ReadFile(paths.FeedImport())
	if json.Unmarshal(raw, &marker) != nil || marker.SetAside == "" {
		t.Fatalf("feed-import.json doesn't name the broken projects.json: %s", raw)
	}
	if _, err := os.Stat(marker.SetAside); err != nil {
		t.Fatalf("set aside as %s: %v", marker.SetAside, err)
	}
}

// Once a rename finished, machine.json keeps only the new name: another
// machine that joins later under an old name keeps its folders, links and
// tiles when this one is renamed again.
func TestFinishedRenameForgetsOldNames(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	m.close()
	m = NewRecordsModule(RecordsDeps{MachineName: "attic"}) // studio -> attic
	var kept pinFile
	if raw, err := os.ReadFile(paths.MachineName()); err != nil || json.Unmarshal(raw, &kept) != nil ||
		kept.Name != "attic" || kept.Renaming != "" || len(kept.From) != 0 {
		t.Fatalf("machine.json after the rename: %s %v", raw, err)
	}
	// Another machine, called studio now, wrote its own folder and link.
	shop := t.TempDir()
	if err := m.Feed.Do(
		feed.PutOp("project", "p1/name", "shop"),
		feed.AddOp("project", "p1/folders", "studio:"+shop),
		feed.AddOp("link", "pairs", "k1@studio k2@studio"),
	); err != nil {
		t.Fatal(err)
	}
	m.close()
	m = NewRecordsModule(RecordsDeps{MachineName: "cellar"}) // attic -> cellar
	t.Cleanup(m.close)
	if ps, _ := m.Feed.Members("link", "pairs"); !slices.Equal(ps, []string{"k1@studio k2@studio"}) {
		t.Fatalf("the other studio's link: %v", ps)
	}
	if fs, _ := m.Feed.Members("project", "p1/folders"); !slices.Equal(fs, []string{"studio:" + shop}) {
		t.Fatalf("the other studio's folder: %v", fs)
	}
}

// projects.json as a real deck keeps it: folders written with ~/, one in
// full, ~ alone, one with a trailing slash, and one folder in two
// projects (from before one project per folder). After the import every
// project has its folders, in full; agents map to their projects through
// them, and the map's hand-placed tiles stay where they were.
const homeProjects = `{"projects": [
  {"id": "pwarden1", "name": "Warden", "folders": ["~/dev/warden"], "folder": "~/dev/warden", "tool": "claude"},
  {"id": "pvision1", "name": "Vision", "folders": [%q], "folder": %q},
  {"id": "phomedir", "name": "Home", "folders": ["~"], "folder": "~"},
  {"id": "psite001", "name": "Site", "folders": ["~/dev/site/", "~/dev/site-docs"], "folder": "~/dev/site/"},
  {"id": "pmono001", "name": "Mono", "folders": ["~/dev/mono"], "folder": "~/dev/mono"},
  {"id": "pmono002", "name": "Mono tools", "folders": ["~/dev/mono"], "folder": "~/dev/mono"},
  {"name": "Old one", "folder": "~/dev/old"}
]}`

// homeFixture makes a home folder with the fixture's folders and writes
// projects.json and positions.json; it gives the home and Vision's folder.
func homeFixture(t *testing.T) (home, vision string) {
	t.Helper()
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	home, vision = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"dev/warden", "dev/site", "dev/site-docs", "dev/mono", "dev/old"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		paths.Projects(): fmt.Sprintf(homeProjects, vision, vision),
		paths.Positions(): `{"version": 1, "zoom": 1.5, "center": {"x": 3, "y": 4}, "agents": {
			"k3f9a2": {"x": 120, "y": 40, "hand": true, "project": "warden"},
			"m7q2xd": {"x": 300, "y": 80, "hand": true, "project": "mono"}}}`,
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, vision
}

// checkHomeProjects checks the list, the agents' projects and the map
// after the import (and after a repair).
func checkHomeProjects(t *testing.T, m *RecordsModule, pos *agentmap.Positions, home, vision string) {
	t.Helper()
	want := map[string][]string{
		"Warden":     {filepath.Join(home, "dev/warden")},
		"Vision":     {vision},
		"Home":       {home},
		"Site":       {filepath.Join(home, "dev/site"), filepath.Join(home, "dev/site-docs")},
		"Mono":       {filepath.Join(home, "dev/mono")},
		"Mono tools": {filepath.Join(home, "dev/mono")},
		"Old one":    {filepath.Join(home, "dev/old")},
	}
	list := m.Projects.List()
	if len(list) != len(want) {
		t.Fatalf("%d projects on the feed, want %d: %+v", len(list), len(want), list)
	}
	for _, p := range list {
		if !slices.Equal(p.Folders, want[p.Name]) || p.Folder != want[p.Name][0] {
			t.Errorf("%s: folders %q (first %q), want %q", p.Name, p.Folders, p.Folder, want[p.Name])
		}
	}
	adm := &admin.Admin{DataDir: paths.Data()}
	m.admin(adm)
	for cwd, name := range map[string]string{
		filepath.Join(home, "dev/warden/backend"): "Warden",
		filepath.Join(vision, "src"):              "Vision",
		filepath.Join(home, "notes"):              "Home",
		filepath.Join(home, "dev/site"):           "Site",
		filepath.Join(home, "dev/site-docs/a"):    "Site",
		filepath.Join(home, "dev/mono/app"):       "Mono", // the first in the list wins a folder two have
		filepath.Join(home, "dev/old"):            "Old one",
	} {
		if p, _ := adm.ProjectOf(cwd); p == nil || p.Name != name {
			t.Errorf("an agent in %s: project %v, want %s", cwd, p, name)
		}
	}
	if p := adm.FolderProblem(); p != "" {
		t.Errorf("folderProblem: %s", p)
	}
	spots := pos.Spots()
	if s := spots["k3f9a2"]; s.X != 120 || s.Y != 40 || !s.Hand {
		t.Errorf("k3f9a2's tile: %+v", s)
	}
	if s := spots["m7q2xd"]; s.X != 300 || s.Y != 80 || !s.Hand {
		t.Errorf("m7q2xd's tile: %+v", s)
	}
}

func TestMigrateWritesHomeFoldersInFull(t *testing.T) {
	home, vision := homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	m.openLinks()
	pos := m.openPositions()
	m.migrate(nil)
	m.repairFolders()
	checkHomeProjects(t, m, pos, home, vision)
	// On the feed itself, in full: another machine reads them as written.
	if fs, _ := m.Feed.Members("project", "pwarden1/folders"); !slices.Equal(fs, []string{"studio:" + filepath.Join(home, "dev/warden")}) {
		t.Errorf("Warden's folders on the feed: %q", fs)
	}
}

// A feed an earlier build wrote with ~/ folders (and feed-import.json, so
// nothing is brought in again) is repaired on the next start, once:
// every project gets its folders back, in their order.
func TestStartRepairsHomeFoldersOnTheFeed(t *testing.T) {
	home, vision := homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	m.Projects.Home = "" // as the earlier build: folders kept as written
	m.openLinks()
	m.openPositions()
	m.migrate(nil)
	if fs, _ := m.Feed.Members("project", "psite001/folders"); !slices.Equal(fs, []string{"studio:~/dev/site/", "studio:~/dev/site-docs"}) {
		t.Fatalf("the earlier build's feed: %q", fs)
	}
	adm := &admin.Admin{DataDir: paths.Data()}
	m.admin(adm)
	if p := adm.FolderProblem(); !strings.Contains(p, "Warden: ~/dev/warden isn't a full path") || !strings.Contains(p, "and ") {
		t.Errorf("folderProblem before the repair: %q", p)
	}
	m.close()

	m = NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	m.openLinks()
	pos := m.openPositions()
	m.migrate(nil) // feed-import.json is there: nothing comes in again
	m.repairFolders()
	checkHomeProjects(t, m, pos, home, vision)
	if n, err := m.Projects.RepairFolders(); n != 0 || err != nil {
		t.Errorf("a second repair: %d, %v", n, err)
	}
}

// The map module reads the project list while the app is wired, before the
// records come in (an empty feed, or folders not yet repaired), and the
// map places tiles as soon as the app runs. So the records settle first:
// once settle returns, the project index already has the projects, and
// placing the deck moves no hand-placed tile.
func TestSettleReadsProjectsBeforeTheMapPlaces(t *testing.T) {
	home, _ := homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	adm := &admin.Admin{DataDir: paths.Data()}
	m.admin(adm)
	m.openLinks()
	pos := m.openPositions()
	adm.Projects() // as NewMapModule does, before the records are in
	m.settle(adm, nil)

	var agents []agentmap.Agent
	for id, cwd := range map[string]string{"k3f9a2": filepath.Join(home, "dev/warden"), "m7q2xd": filepath.Join(home, "dev/mono/app")} {
		p, _ := adm.ProjectOf(cwd)
		if p == nil {
			t.Fatalf("%s in %s: no project once the records settled", id, cwd)
		}
		agents = append(agents, agentmap.Agent{ID: id, Project: p.Name})
	}
	before := pos.Spots()
	if err := pos.Place(agents); err != nil {
		t.Fatal(err)
	}
	for id, s := range pos.Spots() {
		if s != before[id] {
			t.Errorf("%s moved from %+v to %+v", id, before[id], s)
		}
	}
}

// A feed an earlier build damaged: it placed the map before it had the
// projects, so a hand-placed tile went to the place for agents with none,
// saved without hand. The next start puts it back from positions.json,
// once; a tile moved by hand since the import stays where it was put.
func TestRestoreSpotsPutsBackMovedHandTiles(t *testing.T) {
	_, _ = homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	m.openLinks()
	pos := m.openPositions()
	m.migrate(nil) // the earlier build: imported, then the map moved tiles
	if err := m.Feed.Do(
		feed.PutOp("map", "spot/k3f9a2@studio", agentmap.Spot{X: 3948, Y: -708}),                            // moved by the map
		feed.PutOp("map", "spot/m7q2xd@studio", agentmap.Spot{X: 500, Y: 500, Hand: true, Project: "mono"}), // moved by hand since
	); err != nil {
		t.Fatal(err)
	}
	if err := m.positions.Reload(); err != nil {
		t.Fatal(err)
	}
	m.restoreSpots()
	s := pos.Spots()
	if got := s["k3f9a2"]; got != (agentmap.Spot{X: 120, Y: 40, Hand: true, Project: "warden"}) {
		t.Errorf("k3f9a2 not put back: %+v", got)
	}
	if got := s["m7q2xd"]; got.X != 500 || got.Y != 500 || !got.Hand {
		t.Errorf("m7q2xd, moved by hand since the import, was changed: %+v", got)
	}
	var mk feedImport
	raw, _ := os.ReadFile(paths.FeedImport())
	if json.Unmarshal(raw, &mk) != nil || mk.HandRestored == nil {
		t.Fatalf("feed-import.json doesn't say the tiles were checked: %s", raw)
	}
	// The map can't move it by itself now: a spot placed by hand ranks
	// above one the map placed (records.spotRank).
	if err := m.Feed.Do(feed.PutOp("map", "spot/k3f9a2@studio", agentmap.Spot{X: 7, Y: 7})); err != nil {
		t.Fatal(err)
	}
	_ = m.positions.Reload()
	if got := pos.Spots()["k3f9a2"]; got.X != 120 {
		t.Errorf("the map moved a restored hand tile by itself: %+v", got)
	}
	// Once only: a tile moved later stays moved.
	if err := m.Feed.Do(feed.PutOp("map", "spot/k3f9a2@studio", agentmap.Spot{X: 1, Y: 1, Hand: true, Project: "other"})); err != nil {
		t.Fatal(err)
	}
	_ = m.positions.Reload()
	m.restoreSpots()
	if got := pos.Spots()["k3f9a2"]; got.X != 1 {
		t.Errorf("restored a second time: %+v", got)
	}
}
