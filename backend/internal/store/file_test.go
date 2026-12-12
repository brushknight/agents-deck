package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// An agents.json cut short is set aside, not read as no agents, so the
// first save after a restart can't wipe the agents in it.
func TestLoadSetsATruncatedFileAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	s := New(path, "test", "0")
	s.Add(&Entry{A: model.Agent{ID: "a1", Title: "one", Tool: "claude"}})
	s.Add(&Entry{A: model.Agent{ID: "a2", Title: "two", Tool: "claude"}})
	s.Flush()
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, full[:len(full)/2], 0o600); err != nil {
		t.Fatal(err)
	}

	again := New(path, "test", "0")
	again.Load()
	if n := len(again.Snapshot().Agents); n != 0 {
		t.Errorf("read %d agents from a broken file", n)
	}
	again.Flush()
	es, _ := os.ReadDir(dir)
	var aside string
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "agents.json.bad-") {
			aside = e.Name()
		}
	}
	if aside == "" {
		t.Fatalf("nothing set aside: %v", es)
	}
	b, _ := os.ReadFile(filepath.Join(dir, aside))
	if string(b) != string(full[:len(full)/2]) {
		t.Errorf("%s holds %q", aside, b)
	}
}
