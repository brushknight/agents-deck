package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
