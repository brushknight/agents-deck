//go:build e2e

package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Upgrades: a data folder from before meets a newer build. Everything the
// user set (project folders, links, dragged tiles, where the map opens,
// onAway) comes through, and a second start changes nothing.

func init() {
	Add(Scenario{Name: "migrate-old-folder", Run: scenarioMigrate})
	Add(Scenario{Name: "migrate-dirty-feed", Needs: []Feature{Feed, Before}, Run: scenarioDirtyFeed})
	Add(Scenario{Name: "migrate-then-join", Needs: []Feature{Feed}, Run: scenarioMigrateThenJoin})
	Add(Scenario{Name: "feed-flows", Needs: []Feature{Feed}, Run: scenarioFeedFlows})
	Add(Scenario{Name: "gain-the-feed", Needs: []Feature{Feed, NoFeed}, Run: scenarioGainFeed})
}

// oneMachine is the old folder of a deck on its own.
var oneMachine = OldFolder{
	Projects: []OldProject{
		{ID: "pharbor1", Name: "Harbor", Folders: []string{"~/dev/harbor"}},
		{ID: "plight01", Name: "Lighthouse", Folders: []string{"~/dev/lighthouse/", "~/dev/lighthouse-docs"}},
		{ID: "ptide001", Name: "Tidepool", Folders: []string{"ABS/tidepool"}},
		{ID: "phome001", Name: "Notes", Folders: []string{"~"}},
		{Name: "Old pier", Folders: []string{"~/dev/pier"}, OneOnly: true},
	},
	Agents: []OldAgent{
		{ID: "aa11bb", Title: "harbor fix", Folder: "~/dev/harbor"},
		{ID: "cc22dd", Title: "lighthouse docs", Folder: "~/dev/lighthouse/app"},
		{ID: "ee33ff", Title: "tidepool", Folder: "ABS/tidepool"},
		{ID: "gg44hh", Title: "notes", Folder: "~/notes"},
	},
	Links: [][2]string{{"aa11bb", "cc22dd"}, {"cc22dd", "ee33ff"}},
	Spots: map[string]Spot{
		"aa11bb": {X: 144, Y: 0, Hand: true, Project: "harbor"},
		"cc22dd": {X: 720, Y: 384, Hand: true, Project: "lighthouse"},
		"ee33ff": {X: -288, Y: 192, Project: "tidepool"},
		"gg44hh": {X: 0, Y: 576, Hand: true, Project: "notes"},
	},
	Zoom: 1.5, Center: [2]float64{30, -40},
}

// checkKept fails unless d shows o: every project with its folders in
// full, every dragged tile where it was, every link, and the map's zoom
// and centre.
func checkKept(t *testing.T, d *Deck, o OldFolder) {
	t.Helper()
	got := d.ProjectFolders()
	for _, p := range o.Projects {
		var want []string
		for _, f := range p.Folders {
			want = append(want, d.Expand(f))
		}
		if !slices.Equal(got[p.Name], want) {
			t.Errorf("%s: project %s has folders %q, want %q", d.Name, p.Name, got[p.Name], want)
		}
	}
	m := d.Map()
	for id, s := range o.Spots {
		if strings.Contains(id, "@") {
			continue // another machine's agent: shown once the machines have joined
		}
		at, ok := m.Nodes[id]
		if !ok {
			t.Errorf("%s: %s has no tile", d.Name, id)
		} else if s.Hand && at != [2]float64{s.X, s.Y} {
			t.Errorf("%s: dragged tile %s moved to %v, was at %v", d.Name, id, at, [2]float64{s.X, s.Y})
		}
	}
	for _, l := range o.Links {
		if !slices.Contains(m.Lines, l[0]+" "+l[1]) {
			t.Errorf("%s: link %s-%s is gone: %q", d.Name, l[0], l[1], m.Lines)
		}
	}
	if m.Zoom != o.Zoom || m.Center != o.Center {
		t.Errorf("%s: the map opens at zoom %v centre %v, want %v %v", d.Name, m.Zoom, m.Center, o.Zoom, o.Center)
	}
	if !strings.Contains(readFile(d.Dir+"/config.json"), `"onAway": "nothing"`) {
		t.Errorf("%s: config.json lost onAway:\n%s", d.Name, readFile(d.Dir+"/config.json"))
	}
}

// recordFiles are the files of what the user set. agents.json is left
// out: each start notes when it looked at every agent.
var recordFiles = []string{"projects.json", "links.json", "positions.json", "config.json"}

// secondStart restarts d and fails unless nothing it shows or keeps on
// disk changed.
func secondStart(t *testing.T, d *Deck) {
	t.Helper()
	before, files := d.Snapshot(), d.Files(recordFiles...)
	d.Stop()
	d.Start()
	settle(t, d)
	if after := d.Snapshot(); after != before {
		t.Errorf("%s: the second start changed what it shows:\nbefore %s\nafter  %s", d.Name, before, after)
	}
	for name, was := range files {
		if now := readFile(d.Dir + "/" + name); now != was {
			t.Errorf("%s: the second start changed %s:\nbefore %s\nafter  %s", d.Name, name, was, now)
		}
	}
}

// settle waits until what d shows holds still for 3 s (a start finishes
// its migration and placing in the background).
func settle(t *testing.T, d *Deck) {
	t.Helper()
	last, since := "", time.Now()
	Eventually(t, 30*time.Second, d.Name+" settles", func() (bool, string) {
		s := d.Snapshot()
		if s != last {
			last, since = s, time.Now()
		}
		return time.Since(since) >= 3*time.Second, s
	})
}

func scenarioMigrate(t *testing.T) {
	d := NewDeck(t, "attic", Config{"onAway": "nothing", "deviceAddr": ""})
	oneMachine.Write(t, d)
	d.Start()
	settle(t, d)
	checkKept(t, d, oneMachine)
	secondStart(t, d)
	checkKept(t, d, oneMachine)
}

// An earlier build (-before) started on the old folder first and left a
// feed that is wrong; the new build puts it right, once.
func scenarioDirtyFeed(t *testing.T) {
	d := NewDeck(t, "attic", Config{"onAway": "nothing", "deviceAddr": ""})
	oneMachine.Write(t, d)
	d.Bin = *flagBefore
	d.Start()
	settle(t, d)
	_, raw := d.API("GET", "/admin/v1/projects", nil, nil)
	moved, m := 0, d.Map()
	for id, s := range oneMachine.Spots {
		if s.Hand && m.Nodes[id] != [2]float64{s.X, s.Y} {
			moved++
		}
	}
	t.Logf("the earlier build left folders under ~: %v; dragged tiles it moved: %d", strings.Contains(string(raw), `"~`), moved)
	d.Stop()
	d.Bin = ""
	d.Start()
	settle(t, d)
	checkKept(t, d, oneMachine)
	secondStart(t, d)
	checkKept(t, d, oneMachine)
}

// Two machines, each upgrading its own old folder, whose positions hold
// both machines' agents (the other's placed by the deck, its own dragged)
// and whose projects overlap. They upgrade, join and pull each other's
// feed: every dragged tile stays where its machine had it, on both; an
// auto-placed copy never wins over a drag; a drag after the join wins
// everywhere.
func scenarioMigrateThenJoin(t *testing.T) {
	attic := OldFolder{
		Projects: []OldProject{
			{ID: "pharbor1", Name: "Harbor", Folders: []string{"~/dev/harbor"}},
			{ID: "pshared1", Name: "Shared", Folders: []string{"~/dev/shared"}},
		},
		Agents: []OldAgent{{ID: "aa0001", Title: "harbor", Folder: "~/dev/harbor"}, {ID: "aa0002", Title: "shared a", Folder: "~/dev/shared"}},
		Links:  [][2]string{{"aa0001", "aa0002"}},
		Spots: map[string]Spot{
			"aa0001":   {X: 144, Y: 0, Hand: true, Project: "harbor"},
			"aa0002":   {X: 720, Y: 384, Hand: true, Project: "shared"},
			"bb0001@b": {X: 0, Y: 0, Project: "dunes"},
			"bb0002@b": {X: 144, Y: 192, Project: "shared"},
		},
		Zoom: 1.25, Center: [2]float64{10, 20},
	}
	basement := OldFolder{
		Projects: []OldProject{
			{ID: "pdunes01", Name: "Dunes", Folders: []string{"~/dev/dunes"}},
			{ID: "pshared2", Name: "Shared", Folders: []string{"~/dev/shared"}},
			{ID: "pharbor2", Name: "Harbor", Folders: []string{"~/dev/harbor"}},
		},
		Agents: []OldAgent{{ID: "bb0001", Title: "dunes", Folder: "~/dev/dunes"}, {ID: "bb0002", Title: "shared b", Folder: "~/dev/shared"}},
		Links:  [][2]string{{"bb0001", "bb0002"}},
		Spots: map[string]Spot{
			"bb0001":   {X: 1008, Y: 0, Hand: true, Project: "dunes"},
			"bb0002":   {X: 1152, Y: 576, Hand: true, Project: "shared"},
			"aa0001@a": {X: 288, Y: 384, Project: "harbor"},
			"aa0002@a": {X: 0, Y: 768, Project: "shared"},
		},
		Zoom: 0.75, Center: [2]float64{-50, 60},
	}
	a := NewDeck(t, "attic", Config{"onAway": "nothing"})
	b := NewDeck(t, "basement", Config{"onAway": "nothing"})
	attic.Write(t, a)
	basement.Write(t, b)
	a.Start()
	b.Start()
	settle(t, a)
	settle(t, b)
	checkKept(t, a, attic)
	checkKept(t, b, basement)
	Join(t, a, b)

	// Every dragged tile, by its id on each machine.
	dragged := map[string][2]float64{ // id on attic -> spot
		"aa0001": {144, 0}, "aa0002": {720, 384}, "bb0001@b": {1008, 0}, "bb0002@b": {1152, 576},
	}
	onB := func(id string) string { // attic's id for an agent -> basement's
		if s, ok := strings.CutSuffix(id, "@b"); ok {
			return s
		}
		return id + "@a"
	}
	want := func(d *Deck) map[string][2]float64 {
		out := map[string][2]float64{}
		for id, s := range dragged {
			if d == b {
				id = onB(id)
			}
			out[id] = s
		}
		return out
	}
	tiles := func(d *Deck) (bool, string) {
		m := d.Map()
		var bad []string
		for id, s := range want(d) {
			if m.Nodes[id] != s {
				bad = append(bad, fmt.Sprintf("%s at %v, want %v", id, m.Nodes[id], s))
			}
		}
		return len(bad) == 0, strings.Join(bad, "; ")
	}
	for _, d := range []*Deck{a, b} {
		Eventually(t, 60*time.Second, d.Name+" shows every dragged tile where its machine had it", func() (bool, string) { return tiles(d) })
	}
	time.Sleep(5 * time.Second) // and they stay there once the feeds have met
	for _, d := range []*Deck{a, b} {
		if ok, why := tiles(d); !ok {
			t.Errorf("%s: dragged tiles moved after the join: %s", d.Name, why)
		}
		names := d.ProjectFolders()
		for _, n := range []string{"Harbor", "Shared", "Dunes"} {
			if _, ok := names[n]; !ok {
				t.Errorf("%s: project %s missing after the join: %v", d.Name, n, names)
			}
		}
	}

	// A drag after the join wins on both.
	if code, body := b.API("PUT", "/v1/map/positions", map[string]any{"nodes": map[string]any{"aa0001@a": map[string]float64{"x": 1452, "y": 204}}}, nil); code != 204 {
		t.Fatalf("drag on basement: %d %s", code, body)
	}
	dragged["aa0001"] = [2]float64{1452, 204} // on the map's grid: a drag lands on it
	for _, d := range []*Deck{a, b} {
		Eventually(t, 30*time.Second, d.Name+" shows the drag made after the join", func() (bool, string) { return tiles(d) })
	}
}

// Two decks with the feed join: one's project reaches the other.
func scenarioFeedFlows(t *testing.T) {
	a := NewDeck(t, "attic", Config{"onAway": "nothing"})
	b := NewDeck(t, "basement", nil)
	OldFolder{Projects: []OldProject{{ID: "pharbor1", Name: "Harbor", Folders: []string{"~/dev/harbor"}}}, Zoom: 1}.Write(t, a)
	a.Start()
	b.Start()
	Join(t, a, b)
	Eventually(t, 60*time.Second, "basement has attic's project", func() (bool, string) {
		_, ok := b.ProjectFolders()["Harbor"]
		return ok, fmt.Sprint(b.ProjectFolders())
	})
}

// One machine runs a build without the shared feed (-nofeed), joined with
// one that has it; it then upgrades, and the other's records reach it in
// bounded time.
func scenarioGainFeed(t *testing.T) {
	a := NewDeck(t, "attic", Config{"onAway": "nothing"})
	b := NewDeck(t, "basement", nil)
	OldFolder{Projects: []OldProject{{ID: "pharbor1", Name: "Harbor", Folders: []string{"~/dev/harbor"}}}, Zoom: 1}.Write(t, a)
	b.Bin = *flagNoFeed
	a.Start()
	b.Start()
	Join(t, a, b)
	b.Stop()
	b.Bin = ""
	b.Start()
	WaitReachable(t, a, "basement", true)
	Eventually(t, 60*time.Second, "basement has attic's project once it has the feed", func() (bool, string) {
		_, ok := b.ProjectFolders()["Harbor"]
		return ok, fmt.Sprint(b.ProjectFolders())
	})
}
