package app

import (
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// A real deck keeps its links in links.json in the data folder; a demo
// keeps them in memory and writes nothing.
func TestOpenLinks(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	b, err := openLinks(false)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := b.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Fatalf("link: %v %v", ok, err)
	}
	raw, err := os.ReadFile(paths.Links())
	if err != nil || !strings.Contains(string(raw), `"k3f9a2"`) {
		t.Errorf("links.json: %q %v", raw, err)
	}

	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	d, err := openLinks(true)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Fatalf("demo link: %v %v", ok, err)
	}
	if _, err := os.Stat(paths.Links()); !os.IsNotExist(err) {
		t.Errorf("a demo wrote links.json: %v", err)
	}
}
