package main

import (
	"errors"
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// serve --demo wires the demo deck, not the daemon, and keeps its agents in
// memory: saving the deck writes no agents.json in the data folder.
func TestDemoDeckKeepsAgentsInMemory(t *testing.T) {
	w := wireDeck(t, true)
	if w.fleet == nil || w.ctl != server.Controller(w.fleet) || w.lc != nil {
		t.Fatalf("the demo deck's controller is %T (local %T)", w.ctl, w.lc)
	}
	if !w.st.Update("k3f9a2", func(e *store.Entry) bool { e.A.LastPrompt = "made-up"; return true }) {
		t.Fatal("the built-in fleet isn't on the deck")
	}
	w.st.Flush()
	if _, err := os.Stat(paths.Agents()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a demo deck wrote %s: %v", paths.Agents(), err)
	}
}
