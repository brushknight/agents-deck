package records_test

// Two decks that kept positions.json before the shared feed, each with
// spots for the other's agents that its own map laid out by itself, join
// and pull. Every tile placed by hand stays where it was put on both, each
// keeps its own view, and a drag on either after the join wins on both.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// memView is a ViewStore in memory.
type memView struct {
	v     records.View
	found bool
}

func (m *memView) Load() (records.View, bool, error) { return m.v, m.found, nil }
func (m *memView) Save(v records.View) error         { m.v, m.found = v, true; return nil }

func oldPositions(t *testing.T, zoom float64, spots map[string]agentmap.Spot) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"version": agentmap.Version, "zoom": zoom, "center": agentmap.Point{X: zoom * 10, Y: 0}, "agents": spots})
	must(t, err)
	return raw
}

// reopen opens m's map again with its own view, as a start does.
func reopen(t *testing.T, m *machine, views *memView) {
	t.Helper()
	ids := records.MachineIDs{Me: m.name, Tags: func() map[string]string { return map[string]string{m.otherName: m.otherName[:1]} }}
	var err error
	m.pos, m.posRec, err = records.OpenPositions(m.f, ids, views)
	must(t, err)
	m.watch = records.NewWatch(m.f, m.projects, m.linksRec, m.posRec)
}

func TestOldMapsJoinWithoutMovingHandTiles(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	va, vb := &memView{v: records.View{Zoom: 2, Center: agentmap.Point{X: 20}}, found: true}, &memView{}
	reopen(t, a, va)
	reopen(t, b, vb)

	// studio's old file: its own tiles (two by hand, one the map placed)
	// and attic's agents as studio's map laid them out.
	studioHand := map[string]agentmap.Spot{
		"k3f9a2": {X: -3300, Y: 12, Hand: true, Project: "warden"},
		"m7q2xd": {X: 120, Y: 40, Hand: true, Project: "mono"},
	}
	studioOld := map[string]agentmap.Spot{"p4w8zz": {X: 600, Y: 600, Project: "mono"}, "r2d2aa@a": {X: 9, Y: 9}, "c3po00@a": {X: 99, Y: 99}}
	for id, s := range studioHand {
		studioOld[id] = s
	}
	// attic's: its own (one by hand, one the map placed) and studio's agents
	// as attic's map laid them out, mostly not by hand.
	atticHand := map[string]agentmap.Spot{"r2d2aa": {X: 1200, Y: -300, Hand: true, Project: "garden"}}
	atticOld := map[string]agentmap.Spot{
		"r2d2aa": atticHand["r2d2aa"], "c3po00": {X: 1300, Y: -300, Project: "garden"},
		"k3f9a2@s": {X: 2940, Y: 1068}, "m7q2xd@s": {X: 2940, Y: 1140}, "p4w8zz@s": {X: 3012, Y: 1140},
	}

	_, _, err := a.posRec.Import(oldPositions(t, 2, studioOld))
	must(t, err)
	b.w.step(time.Minute) // attic brings its file in later
	added, skipped, err := b.posRec.Import(oldPositions(t, 1, atticOld))
	must(t, err)
	if added != 2 || skipped != 3 {
		t.Fatalf("attic brought in %d spots and left out %d, want only its own 2 (3 of studio's left out)", added, skipped)
	}
	// What an earlier build did on attic: studio's agents' spots written as
	// attic's own, later than studio's (the feed attic has now).
	b.w.step(time.Minute)
	must(t, b.f.Do(
		feed.PutOp(records.CollMap, "spot/k3f9a2@studio", agentmap.Spot{X: 2940, Y: 1068}),
		feed.PutOp(records.CollMap, "spot/p4w8zz@studio", agentmap.Spot{X: 3012, Y: 1140}),
		feed.PutOp(records.CollMap, "view", map[string]any{"zoom": 1, "center": map[string]float64{"x": 0, "y": 0}}),
	))
	must(t, a.posRec.Reload())
	must(t, b.posRec.Reload())

	sync2(t, a, b)

	check := func(when string) {
		t.Helper()
		sa, sb := a.pos.Spots(), b.pos.Spots()
		for id, want := range studioHand {
			if sa[id] != want || sb[id+"@s"] != want {
				t.Errorf("%s: studio's hand tile %s: studio %+v, attic %+v, want %+v", when, id, sa[id], sb[id+"@s"], want)
			}
		}
		for id, want := range atticHand {
			if sb[id] != want || sa[id+"@a"] != want {
				t.Errorf("%s: attic's hand tile %s: attic %+v, studio %+v, want %+v", when, id, sb[id], sa[id+"@a"], want)
			}
		}
		// A tile the map placed: its own machine's placement.
		if got := sa["p4w8zz"]; got != studioOld["p4w8zz"] || sb["p4w8zz@s"] != got {
			t.Errorf("%s: studio's placed tile: studio %+v, attic %+v", when, got, sb["p4w8zz@s"])
		}
		if got := sb["c3po00"]; got != atticOld["c3po00"] || sa["c3po00@a"] != got {
			t.Errorf("%s: attic's placed tile: attic %+v, studio %+v", when, got, sa["c3po00@a"])
		}
		if m := a.pos.Map(nil, nil); m.Zoom != 2 || m.Center != (agentmap.Point{X: 20}) {
			t.Errorf("%s: studio's view %v %v, want its own", when, m.Zoom, m.Center)
		}
		if m := b.pos.Map(nil, nil); m.Zoom != 1 {
			t.Errorf("%s: attic's view %v, want its own", when, m.Zoom)
		}
	}
	check("after the join")

	// A start on each, from the feed: the same.
	reopen(t, a, va)
	reopen(t, b, vb)
	sync2(t, a, b)
	check("after a restart")
	if l, _ := a.f.List(records.CollMap); l["view"] != nil {
		t.Errorf("the view is still on the feed: %s", l["view"])
	}

	// The view moves on one machine only.
	z := 4.0
	must(t, b.pos.Apply(agentmap.Move{Zoom: &z}, nil))
	sync2(t, a, b)
	if m := a.pos.Map(nil, nil); m.Zoom != 2 {
		t.Errorf("attic's zoom reached studio: %v", m.Zoom)
	}
	if vb.v.Zoom != 4 {
		t.Errorf("attic's view not kept on attic: %+v", vb.v)
	}

	// A drag after the join wins on both, on either machine.
	b.w.step(time.Minute)
	must(t, b.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k3f9a2@s": {X: 0, Y: 0}}}, nil))
	dragged := b.pos.Spots()["k3f9a2@s"]
	sync2(t, a, b)
	if got := a.pos.Spots()["k3f9a2"]; got != dragged {
		t.Errorf("attic's drag of studio's tile: studio %+v, want %+v", got, dragged)
	}
	a.w.step(3 * time.Minute)
	must(t, a.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"r2d2aa@a": {X: 360, Y: 360}}}, nil))
	dragged = a.pos.Spots()["r2d2aa@a"]
	sync2(t, a, b)
	if got := b.pos.Spots()["r2d2aa"]; got != dragged {
		t.Errorf("studio's drag of attic's tile: attic %+v, want %+v", got, dragged)
	}
	// And Re-arrange all, which you ask for, lays out the listed tiles on
	// both. Of the ones studio's deck doesn't list (it was given only two
	// agents), attic's agent's stays as it was: only attic removes it.
	// Studio's own are gone (agents that left), on both.
	a.w.step(time.Minute)
	before := a.pos.Spots()
	must(t, a.pos.Apply(agentmap.Move{Arrange: true, All: true}, []agentmap.Agent{{ID: "k3f9a2", Project: "warden"}, {ID: "r2d2aa@a", Project: "garden"}}))
	sync2(t, a, b)
	sa, sb := a.pos.Spots(), b.pos.Spots()
	for _, id := range []string{"k3f9a2", "r2d2aa@a"} {
		bid := strings.TrimSuffix(id, "@a")
		if id == bid {
			bid = id + "@s"
		}
		if got := sa[id]; !got.Laid || got.Hand || sb[bid] != got {
			t.Errorf("Re-arrange all on studio, %s: studio %+v, attic %+v", id, got, sb[bid])
		}
	}
	if got := sa["c3po00@a"]; got != before["c3po00@a"] || sb["c3po00"] != got {
		t.Errorf("Re-arrange all on studio moved or removed attic's agent's tile: studio %+v, attic %+v, was %+v", got, sb["c3po00"], before["c3po00@a"])
	}
	for _, id := range []string{"m7q2xd", "p4w8zz"} {
		if _, ok := sa[id]; ok {
			t.Errorf("studio kept its own unlisted %s", id)
		}
		if _, ok := sb[id+"@s"]; ok {
			t.Errorf("attic kept studio's removed %s", id)
		}
	}
}

// The reported install: both machines ran a build that merged by time
// alone when they joined, so attic's map, placing studio's agents by
// itself later, replaced studio's hand tiles in both copies. Both then
// update: studio's start puts its hand tiles back (RestoreHand, once), and
// they reach attic, which keeps them.
func TestDamagedMapIsRepairedAfterTheUpdate(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	hand := map[string]agentmap.Spot{
		"k3f9a2": {X: -3300, Y: 12, Hand: true, Project: "warden"},
		"m7q2xd": {X: 120, Y: 40, Hand: true},
	}
	old := oldPositions(t, 1, map[string]agentmap.Spot{"k3f9a2": hand["k3f9a2"], "m7q2xd": hand["m7q2xd"], "p4w8zz": {X: 600, Y: 600, Project: "mono"}})
	since := a.w.now()
	oldMerge(func() {
		_, _, err := a.posRec.Import(old)
		must(t, err)
		b.w.step(time.Minute)
		must(t, b.f.Do(
			feed.PutOp(records.CollMap, "spot/k3f9a2@studio", agentmap.Spot{X: 2940, Y: 1068, Project: "warden"}),
			feed.PutOp(records.CollMap, "spot/m7q2xd@studio", agentmap.Spot{X: 2940, Y: 1140}),
		))
		sync2(t, a, b)
		if got := a.pos.Spots()["k3f9a2"]; got.Hand {
			t.Fatalf("the old merge kept the hand tile: the test doesn't damage anything (%+v)", got)
		}
	})

	// The update: studio's start, then the link.
	n, err := a.posRec.RestoreHand(old, since)
	must(t, err)
	if n != 2 {
		t.Errorf("put back %d tiles, want 2", n)
	}
	sync2(t, a, b)
	for id, want := range hand {
		if sa, sb := a.pos.Spots()[id], b.pos.Spots()[id+"@s"]; sa != want || sb != want {
			t.Errorf("%s after the update: studio %+v, attic %+v, want %+v", id, sa, sb, want)
		}
	}
	if got := a.pos.Spots()["p4w8zz"]; got != (agentmap.Spot{X: 600, Y: 600, Project: "mono"}) {
		t.Errorf("a tile the map placed was changed: %+v", got)
	}
	// attic's map placing them again by itself changes nothing.
	b.w.step(time.Minute)
	must(t, b.f.Do(feed.PutOp(records.CollMap, "spot/k3f9a2@studio", agentmap.Spot{X: 1, Y: 1, Project: "warden"})))
	sync2(t, a, b)
	if got := a.pos.Spots()["k3f9a2"]; got != hand["k3f9a2"] {
		t.Errorf("attic's map replaced the repaired tile: %+v", got)
	}
}
