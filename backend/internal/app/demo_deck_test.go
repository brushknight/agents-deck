package app

import (
	"errors"
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// A demo (serve --demo) wires the demo deck, not the daemon, and keeps its agents in
// memory: saving the deck writes no agents.json in the data folder.
func TestDemoDeckKeepsAgentsInMemory(t *testing.T) {
	w := wireDeck(t, true)
	if w.agents.Fleet == nil || w.agents.Ctl != controller.Controller(w.agents.Fleet) || w.agents.Local != nil {
		t.Fatalf("the demo deck's controller is %T (local %T)", w.agents.Ctl, w.agents.Local)
	}
	if !w.agents.Store.Update("k3f9a2", func(e *sessions.Entry) bool { e.A.LastPrompt = "made-up"; return true }) {
		t.Fatal("the built-in fleet isn't on the deck")
	}
	w.agents.Store.Flush()
	if _, err := os.Stat(paths.Agents()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a demo deck wrote %s: %v", paths.Agents(), err)
	}
}
