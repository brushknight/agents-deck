package filestore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// deck: agents in deck order, each with its project.
func deck(ids ...string) []agentmap.Agent {
	var out []agentmap.Agent
	for _, s := range ids {
		id, proj, _ := strings.Cut(s, ":")
		out = append(out, agentmap.Agent{ID: id, Project: proj})
	}
	return out
}

// A positions.json that is there but can't be read is set aside, and the
// next save writes a new one beside it.
func TestOpenSetsAnUnreadableFileAside(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "positions.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"zoom":1,"agents":{}}`), 0o000); err != nil {
		t.Fatal(err)
	}
	p, err := OpenPositions(path, filepath.Join(dir, "map-views.json"))
	if err == nil || len(p.Spots()) != 0 {
		t.Fatalf("unreadable file: %v %+v", err, p.Spots())
	}
	if bad, _ := filepath.Glob(path + ".bad-*"); len(bad) != 1 {
		t.Errorf("unreadable file not kept: %v", bad)
	}
}

func TestFileAndImport(t *testing.T) {
	dir := t.TempDir()
	path, legacy := filepath.Join(dir, "positions.json"), filepath.Join(dir, "map-views.json")
	// The older file: a Desk view with a dragged tile and a laid out one,
	// stamped with projects that have changed since; another view is left.
	old := `{"version": 1, "views": {
		"Desk": {"zoom": 0.5, "center": {"x": 100, "y": 50}, "arranged": 11, "nodes": {
			"g1": {"x": 12, "y": -36, "at": "2026-12-01T10:00:00Z", "hand": true, "project": "old"},
			"g2": {"x": 300, "y": 900, "at": "2026-12-01T10:00:00Z", "project": "older"},
			"gone1": {"x": 600, "y": 0, "at": "2026-12-01T10:00:00Z", "project": "x"}}},
		"Wall": {"zoom": 2, "center": {"x": 0, "y": 0}, "nodes": {"g1": {"x": 9, "y": 9}}}}}`
	if err := os.WriteFile(legacy, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := OpenPositions(path, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Place(deck("g1:Garden", "g2:Garden")); err != nil {
		t.Fatal(err)
	}
	m := p.Map(deck("g1:Garden", "g2:Garden"), nil)
	if m.Zoom != 0.5 || m.Center != (agentmap.Point{X: 100, Y: 50}) {
		t.Errorf("view not imported: %v %v", m.Zoom, m.Center)
	}
	// Nothing moved, and each took its agent's project now.
	s := p.Spots()
	if g := s["g1"]; g != (agentmap.Spot{X: 12, Y: -36, Hand: true, Project: "garden"}) {
		t.Errorf("g1: %+v", g)
	}
	if g := s["g2"]; g != (agentmap.Spot{X: 300, Y: 900, Project: "garden"}) {
		t.Errorf("g2: %+v", g)
	}
	if g := s["gone1"]; g.X != 600 || g.Project != "x" {
		t.Errorf("an agent not on the deck keeps its spot: %+v", g)
	}
	// Saved as positions.json (0600); the older file is untouched.
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("positions.json: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(legacy); string(b) != old {
		t.Error("map-views.json changed")
	}
	var d struct {
		Version int                      `json:"version"`
		Agents  map[string]agentmap.Spot `json:"agents"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &d); err != nil || d.Version != 1 || len(d.Agents) != 3 {
		t.Errorf("file: %v %s", err, b)
	}
	// Opened again: positions.json wins, and the import doesn't run again.
	os.WriteFile(legacy, []byte(`{"version": 1, "views": {"Desk": {"zoom": 3, "nodes": {}}}}`), 0o600)
	q, err := OpenPositions(path, legacy)
	if err != nil || q.Spots()["g1"] != s["g1"] {
		t.Errorf("reopen: %v %+v", err, q.Spots())
	}
	// A broken file is set aside, and the map starts again.
	os.WriteFile(path, []byte("{nope"), 0o600)
	r, err := OpenPositions(path, legacy)
	if err == nil || len(r.Spots()) != 0 {
		t.Errorf("broken file: %v %+v", err, r.Spots())
	}
	if bad, _ := filepath.Glob(path + ".bad-*"); len(bad) != 1 {
		t.Errorf("broken file not kept: %v", bad)
	}
}
