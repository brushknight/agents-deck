package records_test

import (
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// lateMachines opens studio's map before its machines are known (as at
// start: the map is read before the workspace's machines), with a tile
// placed by hand; known() makes attic known.
func lateMachines(t *testing.T) (m *machine, known func()) {
	t.Helper()
	m = newMachine(t, "studio", "attic")
	var k atomic.Bool
	ids := records.MachineIDs{Me: "studio", Tags: func() map[string]string {
		if !k.Load() {
			return nil
		}
		return map[string]string{"attic": "a"}
	}}
	must(t, m.f.Do(feed.PutOp(records.CollMap, "spot/k3f9a2@studio", agentmap.Spot{X: -3300, Y: 12, Hand: true, Project: "warden"})))
	var err error
	m.pos, m.posRec, err = records.OpenPositions(m.f, ids, &memView{})
	must(t, err)
	return m, func() { k.Store(true) }
}

func spotOnFeed(t *testing.T, m *machine, g string) (agentmap.Spot, bool) {
	t.Helper()
	regs, err := m.f.List(records.CollMap)
	must(t, err)
	raw, ok := regs["spot/"+g]
	if !ok {
		return agentmap.Spot{}, false
	}
	var s agentmap.Spot
	must(t, json.Unmarshal(raw, &s))
	return s, true
}

var handTile = agentmap.Spot{X: -3300, Y: 12, Hand: true, Project: "warden"}

// Another machine's agent gets a saved spot on its first layout, also when
// the map was read before the machines were known, as a local tile does:
// it doesn't move when another tile goes, nor after the map is read again.
// The tile placed by hand stays where it was put.
func TestRemoteTileGetsASavedSpot(t *testing.T) {
	m, known := lateMachines(t)
	known()
	deck := []agentmap.Agent{{ID: "k3f9a2", Project: "warden"}, {ID: "m7q2xd", Project: "warden"}, {ID: "bribxa@a", Project: "garden"}}
	must(t, m.pos.Place(deck))
	first, ok := spotOnFeed(t, m, "bribxa@attic")
	if !ok {
		t.Fatal("attic's agent has no saved spot after its first layout")
	}
	m.pos.Remove("m7q2xd") // another tile goes
	must(t, m.posRec.Reload())
	got := m.pos.Spots()["bribxa@a"]
	if got.X != first.X || got.Y != first.Y {
		t.Errorf("attic's agent moved from %+v to %+v", first, got)
	}
	if h := m.pos.Spots()["k3f9a2"]; h != handTile {
		t.Errorf("the tile placed by hand moved: %+v", h)
	}
}

// A spot already saved for another machine's agent (here by that machine)
// is never written over when this map couldn't name the agent when it was
// read: once read again, the tile is where it was saved.
func TestRemoteTileKeepsItsSavedSpot(t *testing.T) {
	m, known := lateMachines(t)
	saved := agentmap.Spot{X: 1212, Y: -300, Project: "garden"}
	must(t, m.f.Do(feed.PutOp(records.CollMap, "spot/bribxa@attic", saved)))
	must(t, m.posRec.Reload()) // the feed changed: read while attic isn't known yet
	known()
	must(t, m.pos.Place([]agentmap.Agent{{ID: "k3f9a2", Project: "warden"}, {ID: "bribxa@a", Project: "garden"}}))
	if s, _ := spotOnFeed(t, m, "bribxa@attic"); s != saved {
		t.Errorf("the saved spot was written over: %+v", s)
	}
	must(t, m.posRec.Reload())
	if s := m.pos.Spots()["bribxa@a"]; s != saved {
		t.Errorf("after reading again: %+v, want %+v", s, saved)
	}
	if s, _ := spotOnFeed(t, m, "k3f9a2@studio"); s != handTile {
		t.Errorf("the tile placed by hand moved: %+v", s)
	}
}
