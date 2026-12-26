package app

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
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
	old := map[string]string{
		paths.Projects():  `{"projects": [{"id": "p00000001", "name": "shop", "folders": ["/src/shop"], "folder": "/src/shop"}, {"name": "blog", "folder": "/src/blog"}]}`,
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
	if len(list) != 2 || list[0].ID != "p00000001" || list[1].Name != "blog" || !slices.Equal(list[1].Folders, []string{"/src/blog"}) {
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
