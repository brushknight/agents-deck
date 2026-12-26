package app

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// An agent removed from the deck after the import (its spot deleted from
// the feed) comes back as a spot with no agent.
func TestRestoreSpotsLeavesRemovedAgentsOut(t *testing.T) {
	_, _ = homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	m.openLinks()
	pos := m.openPositions()
	m.migrate(nil)
	pos.Remove("k3f9a2") // the agent is removed from the deck, as the store does
	if _, ok := pos.Spots()["k3f9a2"]; ok {
		t.Fatal("not removed")
	}
	m.restoreSpots()
	if s, ok := pos.Spots()["k3f9a2"]; ok {
		t.Errorf("a removed agent's spot came back: %+v", s)
	}
	raw, _ := m.Feed.List("map")
	if _, ok := raw["spot/k3f9a2@studio"]; ok {
		t.Errorf("and it is on the feed, for every machine")
	}
}

// Re-arrange all, done by the user after the import, is undone.
func TestRestoreSpotsKeepsRearrangeAll(t *testing.T) {
	_, _ = homeFixture(t)
	m := NewRecordsModule(RecordsDeps{MachineName: "studio"})
	t.Cleanup(m.close)
	m.openLinks()
	pos := m.openPositions()
	m.migrate(nil)
	agents := []agentmap.Agent{{ID: "k3f9a2", Project: "Warden"}, {ID: "m7q2xd", Project: "Mono"}}
	if err := pos.Apply(agentmap.Move{Arrange: true, All: true}, agents); err != nil {
		t.Fatal(err)
	}
	after := pos.Spots()
	m.restoreSpots()
	for id, s := range pos.Spots() {
		if s != after[id] {
			t.Errorf("%s: Re-arrange all undone: %+v -> %+v", id, after[id], s)
		}
	}
}
