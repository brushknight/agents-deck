package teams

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// sameSpots fails t when a spot of before other than those in except differs
// in after in any way (place, time, hand mark or stamp).
func sameSpots(t *testing.T, when string, before, after Layout, except ...string) {
	t.Helper()
	for id, b := range before.Nodes {
		if a, ok := after.Nodes[id]; !slices.Contains(except, id) && (!ok || a != b) {
			t.Errorf("%s: %s changed from %+v to %+v", when, id, b, a)
		}
	}
}

// withinRing says whether p sits one cell step (or less) from one of pts.
func withinRing(p Point, pts []Point) bool {
	for _, q := range pts {
		if math.Abs(p.X-q.X) <= colStep && math.Abs(p.Y-q.Y) <= rowStep {
			return true
		}
	}
	return false
}

// spotsOf is the saved spots of ids.
func spotsOf(l Layout, ids ...string) []Point {
	var out []Point
	for _, id := range ids {
		if s, ok := l.Nodes[id]; ok {
			out = append(out, Point{s.X, s.Y})
		}
	}
	return out
}

// TestNewReportNearManager: a new agent lands within one cell step of its
// manager's other reports, or right under a manager with none (whose own
// spot doesn't change), and no other spot changes at all.
func TestNewReportNearManager(t *testing.T) {
	for _, live := range []bool{true, false} {
		f := org([]int{5, 3}, 3, 4)
		v, _ := OpenViews("")
		f.place(v, t0)
		before := v.Get("Desk")
		f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember})
		f.project["new001"] = "Team A"
		f.placeAs(v, t0.Add(time.Minute), live)
		l := v.Get("Desk")
		s := l.Nodes["new001"]
		if !withinRing(Point{s.X, s.Y}, spotsOf(l, "m0000", "m0001", "m0002", "m0003", "m0004")) || s.Y < l.Nodes["lead00"].Y+rowStep {
			t.Errorf("live %v: new001 at (%g, %g), not next to its manager's reports", live, s.X, s.Y)
		}
		if s.Parent != "lead00" || !s.Tree || s.Hand {
			t.Errorf("live %v: new001's stamp %+v", live, s)
		}
		sameSpots(t, "new report", before, l, "new001")
		// A childless agent gets its first report: right under it, and its
		// own spot doesn't change, now that it leads.
		before = l
		for i := range f.agents {
			if f.agents[i].ID == "one000" {
				f.agents[i].Role = RoleLead
			}
		}
		f.agents = append(f.agents, model.Agent{ID: "new002", Parent: "one000", Role: RoleMember})
		f.named = map[string]bool{"new002": true}
		f.placeAs(v, t0.Add(2*time.Minute), live)
		l = v.Get("Desk")
		m := l.Nodes["one000"]
		if s := l.Nodes["new002"]; !withinRing(Point{s.X, s.Y}, []Point{{m.X, m.Y + rowStep}}) || s.Y < m.Y+rowStep {
			t.Errorf("live %v: new002 at (%g, %g), not under its manager at (%g, %g)", live, s.X, s.Y, m.X, m.Y)
		}
		sameSpots(t, "first report", before, l, "new002")
	}
}

// TestHandSpotsStay: tiles moved by hand never move on any read, whatever
// joins or relinks; a relinked one only gets its new stamp.
func TestHandSpotsStay(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0001": {X: 3000, Y: 1500}, "one001": {X: -3000, Y: 1500}}}, t0.Add(time.Minute))
	before := v.Get("Desk")
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember})
	f.relink("m0001", "lead01")
	for i, live := range []bool{true, false, true} {
		f.placeAs(v, t0.Add(time.Duration(2+i)*time.Minute), live)
	}
	l := v.Get("Desk")
	for _, id := range []string{"m0001", "one001"} {
		b, a := before.Nodes[id], l.Nodes[id]
		if a.X != b.X || a.Y != b.Y || a.At != b.At || !a.Hand {
			t.Errorf("%s moved: %+v, was %+v", id, a, b)
		}
	}
	if s := l.Nodes["m0001"]; s.Parent != "lead01" {
		t.Errorf("m0001's stamp after the relink: %+v", s)
	}
	sameSpots(t, "after the relink", before, l, "new001", "m0001")
}

// TestReparentMovesOnlyThatTile: a tile nobody moved goes next to its new
// manager and nothing else moves; a tile moved by hand doesn't move at all.
func TestReparentMovesOnlyThatTile(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	before := v.Get("Desk")
	f.relink("m0004", "lead01")
	f.placeLive(v, t0.Add(time.Minute))
	l := v.Get("Desk")
	s := l.Nodes["m0004"]
	if !withinRing(Point{s.X, s.Y}, spotsOf(l, "m0100", "m0101", "m0102")) || s.Parent != "lead01" {
		t.Errorf("m0004 after the relink: %+v", s)
	}
	sameSpots(t, "automatic tile relinked", before, l, "m0004")
	// Moved by hand, then relinked: nothing moves, only its stamp changes.
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0003": {X: 3000, Y: 1500}}}, t0.Add(2*time.Minute))
	before = v.Get("Desk")
	f.relink("m0003", "lead01")
	f.placeLive(v, t0.Add(3*time.Minute))
	l = v.Get("Desk")
	sameSpots(t, "hand tile relinked", before, l, "m0003")
	if b, a := before.Nodes["m0003"], l.Nodes["m0003"]; a.X != b.X || a.Y != b.Y || a.Parent != "lead01" {
		t.Errorf("m0003 after the relink: %+v", a)
	}
}

// reparentFleet: eight reports of the top agent that the team file then
// gives to two managers, mgr00a and mgr00b. Five were moved by hand (two
// next to their new manager's block, three far from it); of the automatic
// ones, a00001 and a00003 sit within one cell step of their new manager's
// block and a00002 far from it. fixed says whether the view had the
// one-time fix; without it, stray1 is an old unstamped tile far from
// mgr00a, for the fix's own move.
func reparentFleet(fixed bool) ([]model.Agent, Layout) {
	at := t0.Add(-time.Hour)
	top := func(x, y float64, hand bool) Spot {
		return Spot{X: x, Y: y, At: at, Hand: hand, Parent: "top001", Tree: true}
	}
	agents := []model.Agent{
		{ID: "top001", Role: RoleLead},
		{ID: "mgr00a", Parent: "top001", Role: RoleLead},
		{ID: "mgr00b", Parent: "top001", Role: RoleLead},
		{ID: "kid00a", Parent: "mgr00a", Role: RoleMember},
	}
	l := Layout{Zoom: 1, Arranged: arrangeVersion, Groups: map[string]Frame{}, Nodes: map[string]Spot{
		"top001": {X: -60, Y: 12, At: at, Lead: true, Tree: true},
		"mgr00a": {X: -2076, Y: 204, At: at, Hand: true, Parent: "top001", Lead: true, Tree: true},
		"mgr00b": {X: 1500, Y: 204, At: at, Parent: "top001", Lead: true, Tree: true},
		"kid00a": {X: -2076, Y: 396, At: at, Parent: "mgr00a", Tree: true},
		"h00001": top(-1908, 396, true),
		"h00002": top(3000, 1020, true),
		"h00003": top(1500, 396, true),
		"h00004": top(-492, 1500, true),
		"h00005": top(4020, 204, true),
		"a00001": top(-2244, 396, false),
		"a00002": top(3324, 1596, false),
		"a00003": top(1668, 396, false),
	}}
	for _, id := range []string{"h00001", "h00002", "h00003", "h00004", "h00005", "a00001", "a00002", "a00003"} {
		agents = append(agents, model.Agent{ID: id, Parent: "top001", Role: RoleMember})
	}
	if fixed {
		l.Fixed = fixVersion
	} else {
		agents = append(agents, model.Agent{ID: "stray1", Parent: "mgr00a", Role: RoleMember})
		l.Nodes["stray1"] = Spot{X: 5004, Y: 204, At: at, Live: true}
	}
	return agents, l
}

// TestReparentKeepsNearTiles: the team file gives eight reports of the top
// agent to two managers. Hand tiles stay, byte for byte but the stamp;
// automatic tiles within one cell step of the new manager's block stay and
// are stamped; only a00002, far from it, moves next to it. Nothing else
// moves, on an open or a live read, and the same on a view the one-time fix
// hasn't run on yet, where the fix also puts back its own stray.
func TestReparentKeepsNearTiles(t *testing.T) {
	newMgr := map[string]string{"h00001": "mgr00a", "h00002": "mgr00a", "a00001": "mgr00a", "a00002": "mgr00a",
		"h00003": "mgr00b", "h00004": "mgr00b", "h00005": "mgr00b", "a00003": "mgr00b"}
	var where Point
	for _, c := range []struct {
		fixed, open bool
	}{{true, true}, {true, false}, {false, true}} {
		agents, l := reparentFleet(c.fixed)
		v, _ := OpenViews("")
		v.doc.Views["Desk"] = l
		for i, a := range agents {
			if p, ok := newMgr[a.ID]; ok {
				agents[i].Parent = p
			}
		}
		openFix(v, agents, nil, t0, c.open)
		got := v.Get("Desk")
		name := fmt.Sprintf("fixed %v, open %v", c.fixed, c.open)
		for id, b := range l.Nodes {
			a := got.Nodes[id]
			if id == "a00002" || id == "stray1" {
				continue
			}
			want := b
			if p, ok := newMgr[id]; ok {
				want.Parent = p
			}
			want.Live = false
			if !c.fixed && id == "top001" {
				want.Tree = true
			}
			if a != want {
				t.Errorf("%s: %s is %+v, want %+v", name, id, a, want)
			}
		}
		a := got.Nodes["a00002"]
		if !withinRing(Point{a.X, a.Y}, spotsOf(got, "kid00a", "h00001", "a00001")) || a.Parent != "mgr00a" || !a.Tree {
			t.Errorf("%s: a00002 at %+v", name, a)
		}
		if where == (Point{}) {
			where = Point{a.X, a.Y}
		} else if (Point{a.X, a.Y}) != where {
			t.Errorf("%s: a00002 at (%g, %g), at (%g, %g) the first time", name, a.X, a.Y, where.X, where.Y)
		}
		if !c.fixed {
			s := got.Nodes["stray1"]
			if s.X == 5004 || s.Parent != "mgr00a" || got.Fixed != fixVersion {
				t.Errorf("%s: stray1 at %+v, fixed %d", name, s, got.Fixed)
			}
		}
		for _, open := range []bool{true, false} {
			openFix(v, agents, nil, t0.Add(time.Minute), open)
			if again := v.Get("Desk"); !reflect.DeepEqual(again, got) {
				sameSpots(t, name+", the next read", got, again)
				t.Errorf("%s: the next read (open %v) changed the view", name, open)
			}
		}
	}
}

// TestStartUnderTopThenReparent: an agent shows up before the team file
// names its manager, so it goes with the top agent's reports; when the file
// names the manager it moves once, next to it, and then stays.
func TestStartUnderTopThenReparent(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "top001", Role: RoleMember})
	f.placeLive(v, t0.Add(time.Minute))
	first := v.Get("Desk")
	if s := first.Nodes["new001"]; s.Parent != "top001" || s.Y < first.Nodes["top001"].Y+rowStep {
		t.Errorf("new001 under the top agent: %+v", s)
	}
	f.relink("new001", "lead01")
	moves := 0
	prev := first
	for i, live := range []bool{true, false, true, false} {
		f.placeAs(v, t0.Add(time.Duration(2+i)*time.Minute), live)
		now := v.Get("Desk")
		if a, b := now.Nodes["new001"], prev.Nodes["new001"]; a.X != b.X || a.Y != b.Y {
			moves++
		}
		sameSpots(t, "after the team file named its manager", prev, now, "new001")
		prev = now
	}
	if s := prev.Nodes["new001"]; moves != 1 || !withinRing(Point{s.X, s.Y}, spotsOf(prev, "m0100", "m0101", "m0102")) {
		t.Errorf("new001 moved %d times, to %+v", moves, s)
	}
}

// TestLeaveMovesNothing: an agent that leaves leaves a gap; no other tile
// moves, live or as the map opens.
func TestLeaveMovesNothing(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	before := v.Get("Desk")
	f.agents = slices.DeleteFunc(f.agents, func(a model.Agent) bool { return a.ID == "m0002" })
	f.placeLive(v, t0.Add(time.Minute))
	f.place(v, t0.Add(2*time.Minute))
	sameSpots(t, "after a leave", before, v.Get("Desk"))
}

// TestManagerLeaves: when a manager leaves the map, its reports keep their
// spots and their stamps.
func TestManagerLeaves(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	before := v.Get("Desk")
	f.agents = slices.DeleteFunc(f.agents, func(a model.Agent) bool { return a.ID == "lead00" })
	f.placeLive(v, t0.Add(time.Minute))
	f.place(v, t0.Add(2*time.Minute))
	sameSpots(t, "after the manager left", before, v.Get("Desk"))
}

// TestReparentedLeadMovesAlone: a lead given another manager moves next to
// it; its reports stay where they are (until Tidy up).
func TestReparentedLeadMovesAlone(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	before := v.Get("Desk")
	f.relink("lead00", "lead01")
	f.placeLive(v, t0.Add(time.Minute))
	f.place(v, t0.Add(2*time.Minute))
	l := v.Get("Desk")
	sameSpots(t, "a relinked lead", before, l, "lead00")
	if a, b := l.Nodes["lead00"], before.Nodes["lead00"]; a.X == b.X && a.Y == b.Y {
		t.Errorf("lead00 didn't move to its new manager: %+v", a)
	}
}

// TestSecondOpenWritesNothing: after a join, the first read saves the new
// tile; the next opens and live reads write nothing.
func TestSecondOpenWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "map-views.json")
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews(path)
	f.place(v, t0)
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember})
	f.place(v, t0.Add(time.Minute))
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for i, live := range []bool{false, true} {
		f.placeAs(v, t0.Add(time.Duration(2+i)*time.Minute), live)
		st, _ := os.Stat(path)
		now, _ := os.ReadFile(path)
		if !st.ModTime().Equal(old) || string(now) != string(raw) {
			t.Errorf("read %d (live %v) wrote the views file", i, live)
		}
	}
}

// TestShowWritesNothing: before the team file is known, a read places new
// agents for the page but saves nothing.
func TestShowWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "map-views.json")
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews(path)
	f.place(v, t0)
	before := v.Get("Desk")
	raw, _ := os.ReadFile(path)
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember})
	f.relink("m0004", "lead01")
	for _, open := range []bool{true, false} {
		m := BuildMap(Empty(), f.agents, "Desk")
		v.Show("Desk", &m, f.project, t0.Add(time.Minute), open)
		if i := slices.IndexFunc(m.Nodes, func(n Node) bool { return n.ID == "new001" }); m.Nodes[i].Y == 0 && m.Nodes[i].X == 0 {
			t.Errorf("open %v: new001 not placed for the page", open)
		}
	}
	if now, _ := os.ReadFile(path); !reflect.DeepEqual(v.Get("Desk"), before) || string(now) != string(raw) {
		t.Error("Show saved something")
	}
}

// fixFleet is a deck shaped like the one the fix is for: a manager
// (mgr001, moved by hand) with a report it moved by hand (rep001), an
// automatic report placed inside the block with an old stamp (in0001), and
// two automatic reports an older build left at the far ends of the top row
// with no stamp and live marks (new001, new002); a tile moved by hand far
// away with no stamp (far001); and an automatic tile whose manager isn't on
// the map (orph01).
func fixFleet() ([]model.Agent, map[string]string, Layout) {
	agents := []model.Agent{
		{ID: "top001", Role: RoleLead},
		{ID: "mgr001", Parent: "top001", Role: RoleLead},
		{ID: "rep001", Parent: "mgr001", Role: RoleMember},
		{ID: "in0001", Parent: "mgr001", Role: RoleMember},
		{ID: "new001", Parent: "mgr001", Role: RoleMember},
		{ID: "new002", Parent: "mgr001", Role: RoleMember},
		{ID: "far001", Parent: "top001", Role: RoleMember},
		{ID: "orph01", Parent: "gone01", Role: RoleMember},
	}
	project := map[string]string{"mgr001": "Rooms", "rep001": "Rooms", "in0001": "Rooms", "new001": "Rooms", "new002": "Rooms"}
	at := t0.Add(-time.Hour)
	l := Layout{Zoom: 1, Arranged: arrangeVersion, Groups: map[string]Frame{}, Nodes: map[string]Spot{
		"top001": {X: -60, Y: 12, At: at, Parent: "", Lead: true, Tree: true},
		"mgr001": {X: -2076, Y: 204, At: at, Hand: true},
		"rep001": {X: -2076, Y: 468, At: at, Hand: true},
		"in0001": {X: -1908, Y: 468, At: at, Parent: "top001", Tree: true},
		"new001": {X: -2412, Y: 204, At: at, Live: true},
		"new002": {X: 2364, Y: 204, At: at, Live: true},
		"far001": {X: 4020, Y: 1932, At: at, Hand: true},
		"orph01": {X: 5004, Y: 204, At: at},
	}}
	return agents, project, l
}

// openFix reads the fix fleet's map: as it opens (with the deck's full list)
// or live.
func openFix(v *Views, agents []model.Agent, project map[string]string, at time.Time, open bool) {
	file := Empty()
	file.Root = "top001"
	m := BuildMap(file, agents, "Desk")
	for i := range m.Nodes {
		m.Nodes[i].DefaultParent = m.Nodes[i].ID == "far001"
	}
	if open {
		var ids []string
		for _, a := range agents {
			ids = append(ids, a.ID)
		}
		m.OnDeck(ids)
		v.Place("Desk", &m, project, at)
	} else {
		v.PlaceLive("Desk", &m, project, at)
	}
}

// TestFixOnce: on the deck it is for, the one-time fix moves exactly the two
// automatic tiles left at the far ends (next to their manager's other
// reports, in id order), skips tiles moved by hand and tiles whose manager
// isn't on the map, then stamps every spot and clears the live marks. Live
// reads never make it, and the second open moves and writes nothing.
func TestFixOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "map-views.json")
	agents, project, l := fixFleet()
	v, _ := OpenViews(path)
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, false)
	if got := v.Get("Desk"); got.Fixed != 0 || got.Nodes["new001"] != l.Nodes["new001"] {
		t.Fatalf("a live read made the fix: %+v", got.Nodes["new001"])
	}
	openFix(v, agents, project, t0.Add(time.Minute), true)
	got := v.Get("Desk")
	want := map[string]Point{"new001": {-2076, 660}, "new002": {-1908, 660}}
	for id, s := range got.Nodes {
		b := l.Nodes[id]
		if p, ok := want[id]; ok {
			if s.X != p.X || s.Y != p.Y {
				t.Errorf("%s fixed to (%g, %g), want %v", id, s.X, s.Y, p)
			}
		} else if s.X != b.X || s.Y != b.Y || s.Hand != b.Hand {
			t.Errorf("%s moved: %+v, was %+v", id, s, b)
		}
		if s.Live {
			t.Errorf("%s kept its live mark", id)
		}
	}
	for id, p := range map[string]string{"new001": "mgr001", "in0001": "mgr001", "rep001": "mgr001", "far001": "top001", "mgr001": "top001"} {
		if s := got.Nodes[id]; !s.Tree || s.Parent != p {
			t.Errorf("%s's stamp after the fix: %+v, want %s", id, s, p)
		}
	}
	if s := got.Nodes["orph01"]; s.Tree {
		t.Errorf("orph01, whose manager isn't on the map, was stamped: %+v", s)
	}
	if got.Fixed != fixVersion {
		t.Errorf("fixed %d after the fix", got.Fixed)
	}
	raw, _ := os.ReadFile(path)
	openFix(v, agents, project, t0.Add(2*time.Minute), true)
	if now, _ := os.ReadFile(path); string(now) != string(raw) || !reflect.DeepEqual(v.Get("Desk"), got) {
		t.Error("the second open changed the view")
	}
}

// TestFixOnceStraysTogether: two automatic tiles of one manager left side
// by side far away don't keep each other in place: the block they are
// measured against is the manager and the reports that stay (moved by hand,
// or stamped with it), so both go next to the manager. With no such report,
// the block is the manager and the cell under it.
func TestFixOnceStraysTogether(t *testing.T) {
	for _, alone := range []bool{false, true} {
		agents, project, l := fixFleet()
		a := l.Nodes["new001"]
		a.X = 2196
		l.Nodes["new001"] = a
		if alone {
			delete(l.Nodes, "rep001")
			delete(l.Nodes, "in0001")
			agents = slices.DeleteFunc(agents, func(a model.Agent) bool { return a.ID == "rep001" || a.ID == "in0001" })
		}
		v, _ := OpenViews("")
		v.doc.Views["Desk"] = l
		openFix(v, agents, project, t0, true)
		got := v.Get("Desk")
		mgr := got.Nodes["mgr001"]
		for _, id := range []string{"new001", "new002"} {
			s := got.Nodes[id]
			other := map[string]string{"new001": "new002", "new002": "new001"}[id]
			block := append(spotsOf(got, "rep001", other), Point{mgr.X, mgr.Y + rowStep})
			if !withinRing(Point{s.X, s.Y}, block) || s.Y <= mgr.Y || !s.Tree || s.Parent != "mgr001" {
				t.Errorf("alone %v: %s at (%g, %g), stamp %q, manager at (%g, %g)", alone, id, s.X, s.Y, s.Parent, mgr.X, mgr.Y)
			}
		}
		sameSpots(t, "the fix", l, got, "new001", "new002", "top001", "mgr001", "rep001", "in0001", "far001", "orph01")
		for _, id := range []string{"top001", "mgr001", "rep001", "in0001", "far001", "orph01"} {
			if b, ok := l.Nodes[id]; ok && (got.Nodes[id].X != b.X || got.Nodes[id].Y != b.Y) {
				t.Errorf("alone %v: %s moved", alone, id)
			}
		}
	}
}

// TestLateManager: orph01, an old automatic tile with no stamp, whose
// manager wasn't on the map at the fix, gets the fix's rule when its manager
// shows up: far from it, it moves next to it, once, and never again; close
// to it, it is only stamped. Nothing else moves.
func TestLateManager(t *testing.T) {
	for _, near := range []bool{false, true} {
		agents, project, l := fixFleet()
		v, _ := OpenViews("")
		v.doc.Views["Desk"] = l
		openFix(v, agents, project, t0, true)
		fixed := v.Get("Desk")
		if s := fixed.Nodes["orph01"]; s.Tree {
			t.Fatalf("orph01 stamped before its manager came: %+v", s)
		}
		if near {
			o := fixed.Nodes["orph01"]
			o.X, o.Y = 108, 396 // next to where gone01 lands, under top001
			fixed.Nodes["orph01"] = o
			v.doc.Views["Desk"] = fixed
			fixed = v.Get("Desk")
		}
		agents = append(agents, model.Agent{ID: "gone01", Parent: "top001", Role: RoleLead})
		openFix(v, agents, project, t0.Add(time.Minute), false)
		got := v.Get("Desk")
		mgr, o, b := got.Nodes["gone01"], got.Nodes["orph01"], fixed.Nodes["orph01"]
		if !o.Tree || o.Parent != "gone01" {
			t.Errorf("near %v: orph01's stamp: %+v", near, o)
		}
		if near && (o.X != b.X || o.Y != b.Y) {
			t.Errorf("near %v: orph01 moved from (%g, %g) to (%g, %g), manager at (%g, %g)", near, b.X, b.Y, o.X, o.Y, mgr.X, mgr.Y)
		}
		if !near && (o.X != mgr.X || o.Y != mgr.Y+rowStep) {
			t.Errorf("near %v: orph01 at (%g, %g), manager at (%g, %g)", near, o.X, o.Y, mgr.X, mgr.Y)
		}
		sameSpots(t, "the manager came", fixed, got, "orph01")
		for i, open := range []bool{false, true, false} {
			openFix(v, agents, project, t0.Add(time.Duration(2+i)*time.Minute), open)
			if again := v.Get("Desk"); !reflect.DeepEqual(again, got) {
				sameSpots(t, "a later read", got, again)
				t.Errorf("near %v: read %d changed the view", near, i)
			}
		}
	}
}

// TestFarHandReport: a report he dragged far from its manager's block
// doesn't pull a new report after it; the new one lands next to the block.
func TestFarHandReport(t *testing.T) {
	agents, project, l := fixFleet()
	v, _ := OpenViews("")
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, true)
	fixed := v.Get("Desk")
	r := fixed.Nodes["rep001"]
	r.X, r.Y = 1500, 1500
	fixed.Nodes["rep001"] = r
	v.doc.Views["Desk"] = fixed
	fixed = v.Get("Desk")
	agents = append(agents, model.Agent{ID: "new003", Parent: "mgr001", Role: RoleMember})
	openFix(v, agents, project, t0.Add(time.Minute), false)
	got := v.Get("Desk")
	p := got.Nodes["new003"]
	if !withinRing(Point{p.X, p.Y}, spotsOf(got, "in0001", "new001", "new002")) || withinRing(Point{p.X, p.Y}, spotsOf(got, "rep001")) {
		t.Errorf("new003 at (%g, %g)", p.X, p.Y)
	}
	sameSpots(t, "new003 came", fixed, got)
}

// TestReparentAboveManager: a tile nobody moved, left above its new
// manager's first row (here level with the top agent's reports, over the
// manager), moves under it when the team file gives it that manager; a
// report never sits above its manager. Nothing else moves.
func TestReparentAboveManager(t *testing.T) {
	at := t0.Add(-time.Hour)
	agents := []model.Agent{
		{ID: "top001", Role: RoleLead},
		{ID: "mgr0aa", Parent: "top001", Role: RoleLead},
		{ID: "rep0aa", Parent: "top001", Role: RoleMember},
	}
	l := Layout{Zoom: 1, Arranged: arrangeVersion, Fixed: fixVersion, Groups: map[string]Frame{}, Nodes: map[string]Spot{
		"top001": {X: 0, Y: 12, At: at, Lead: true, Tree: true},
		"mgr0aa": {X: 0, Y: 396, At: at, Parent: "top001", Lead: true, Tree: true},
		"rep0aa": {X: 168, Y: 204, At: at, Parent: "top001", Tree: true},
	}}
	v, _ := OpenViews("")
	v.doc.Views["Desk"] = l
	agents[2].Parent = "mgr0aa"
	openFix(v, agents, nil, t0, false)
	got := v.Get("Desk")
	if s := got.Nodes["rep0aa"]; math.Abs(s.X) > 24 || s.Y != 396+rowStep || s.Parent != "mgr0aa" { // under it, on the grid
		t.Errorf("rep0aa after the relink: %+v", s)
	}
	sameSpots(t, "rep0aa relinked", l, got, "rep0aa")
}

// TestFixOnceLevelWithManager: the one-time fix puts back an automatic tile
// with no stamp level with its manager, even right beside it.
func TestFixOnceLevelWithManager(t *testing.T) {
	agents, project, l := fixFleet()
	n := l.Nodes["new001"]
	n.X = -1908
	l.Nodes["new001"] = n
	v, _ := OpenViews("")
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, true)
	got := v.Get("Desk")
	if s := got.Nodes["new001"]; s.Y < l.Nodes["mgr001"].Y+rowStep || !withinRing(Point{s.X, s.Y}, spotsOf(got, "rep001", "in0001", "new002")) {
		t.Errorf("new001 after the fix: %+v", s)
	}
}

// TestFixBoxFarHandReport: a report dragged far from its manager doesn't
// stretch the block the fix measures against: an automatic tile next to it
// is still put back.
func TestFixBoxFarHandReport(t *testing.T) {
	agents, project, l := fixFleet()
	r := l.Nodes["rep001"]
	r.X, r.Y = 2196, 1500
	l.Nodes["rep001"] = r
	n := l.Nodes["new002"]
	n.Y = 1500
	l.Nodes["new002"] = n
	v, _ := OpenViews("")
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, true)
	got := v.Get("Desk")
	mgr := got.Nodes["mgr001"]
	if s := got.Nodes["new002"]; s.Y <= mgr.Y || !withinRing(Point{s.X, s.Y}, spotsOf(got, "in0001", "new001")) {
		t.Errorf("new002 after the fix: %+v, manager at (%g, %g)", s, mgr.X, mgr.Y)
	}
	if s := got.Nodes["rep001"]; s.X != 2196 || s.Y != 1500 {
		t.Errorf("rep001 moved: %+v", s)
	}
}

// TestTieRuleB: with option B (a row the block uses first), the same fix
// fills the reports' row across instead of the column down.
func TestTieRuleB(t *testing.T) {
	tieRule = tieRowsFirst
	defer func() { tieRule = tieColumnsFirst }()
	agents, project, l := fixFleet()
	v, _ := OpenViews("")
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, true)
	got := v.Get("Desk")
	for id, p := range map[string]Point{"new001": {-2244, 468}, "new002": {-2412, 468}} {
		if s := got.Nodes[id]; s.X != p.X || s.Y != p.Y {
			t.Errorf("%s at (%g, %g), want %v", id, s.X, s.Y, p)
		}
	}
}

// TestPlacementsAtOnce: two reads at once, each seeing a different new
// agent of one manager, never put them on the same cell.
func TestPlacementsAtOnce(t *testing.T) {
	for range 20 {
		f := org([]int{5, 3}, 3, 4)
		v, _ := OpenViews("")
		f.place(v, t0)
		var wg sync.WaitGroup
		for _, id := range []string{"new001", "new002"} {
			g := fleet{agents: append(slices.Clone(f.agents), model.Agent{ID: id, Parent: "lead00", Role: RoleMember}), project: f.project}
			wg.Add(1)
			go func() {
				defer wg.Done()
				g.placeLive(v, t0.Add(time.Minute))
			}()
		}
		wg.Wait()
		a, b := v.Get("Desk").Nodes["new001"], v.Get("Desk").Nodes["new002"]
		if boxesMeet(Point{a.X, a.Y}, Point{b.X, b.Y}) {
			t.Fatalf("both on (%g, %g) and (%g, %g)", a.X, a.Y, b.X, b.Y)
		}
	}
}

// TestGoneSpotsTaken: the spot of an agent that left (not forgotten yet)
// still counts as taken: a new agent doesn't land on it.
func TestGoneSpotsTaken(t *testing.T) {
	f := org([]int{5, 3}, 3, 4)
	v, _ := OpenViews("")
	f.place(v, t0)
	gone := v.Get("Desk").Nodes["m0004"]
	f.agents = slices.DeleteFunc(f.agents, func(a model.Agent) bool { return a.ID == "m0004" })
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember})
	f.placeLive(v, t0.Add(time.Minute))
	if s := v.Get("Desk").Nodes["new001"]; boxesMeet(Point{s.X, s.Y}, Point{gone.X, gone.Y}) {
		t.Errorf("new001 at (%g, %g), on the spot m0004 left at (%g, %g)", s.X, s.Y, gone.X, gone.Y)
	}
}

// TestFixNeedsSave: when the views file can't be written, the fix doesn't
// count: the next open makes it again.
func TestFixNeedsSave(t *testing.T) {
	block := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(block, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	agents, project, l := fixFleet()
	v, _ := OpenViews(filepath.Join(block, "map-views.json")) // under a file: never written
	v.doc.Views["Desk"] = l
	openFix(v, agents, project, t0, true)
	if got := v.Get("Desk"); got.Fixed != 0 || got.Nodes["new001"] != l.Nodes["new001"] {
		t.Errorf("an unsaved fix counted: fixed %d, new001 %+v", got.Fixed, got.Nodes["new001"])
	}
}
