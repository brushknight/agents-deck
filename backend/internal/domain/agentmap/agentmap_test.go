package agentmap

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
)

// deck: agents in deck order; "id:project" ("id" alone: no project).
func deck(spec ...string) []Agent {
	var out []Agent
	for _, s := range spec {
		id, proj, _ := strings.Cut(s, ":")
		out = append(out, Agent{ID: id, Project: proj})
	}
	return out
}

func mem(t *testing.T) *Positions {
	t.Helper()
	p, err := Open("", "")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// placed places agents, as the deck does when they join, and is the map.
func placed(t *testing.T, p *Positions, agents []Agent, pairs []links.Pair) Map {
	t.Helper()
	if err := p.Place(agents); err != nil {
		t.Fatal(err)
	}
	return p.Map(agents, pairs)
}

// keepsAir fails when two tiles, with their tags, sit closer than air.
func keepsAir(t *testing.T, spots map[string]Spot) {
	t.Helper()
	for a, s := range spots {
		for b, o := range spots {
			if a < b && crowds(Point{s.X, s.Y}, Point{o.X, o.Y}) {
				t.Errorf("%s at %v is closer than %v to %s at %v", a, s, air, b, o)
			}
		}
	}
}

func onGrid(t *testing.T, spots map[string]Spot) {
	t.Helper()
	for id, s := range spots {
		if snap(s.X) != s.X || snap(s.Y) != s.Y {
			t.Errorf("%s off the grid: %v", id, s)
		}
	}
}

func TestFirstReadLaysOutByProject(t *testing.T) {
	p := mem(t)
	agents := deck("w1:Weather", "g1:Garden", "free1", "g2:Garden", "w2:Weather", "g3:garden", "g4:Garden", "g5:Garden", "free2")
	m := placed(t, p, agents, nil)
	if len(m.Nodes) != len(agents) || m.Nodes[0].ID != "w1" {
		t.Fatalf("nodes in deck order: %+v", m.Nodes)
	}
	s := p.Spots()
	keepsAir(t, s)
	onGrid(t, s)
	// Garden first (by name, any case), then Weather, then no project.
	before := func(a, b Spot) bool { return a.Y < b.Y || a.Y == b.Y && a.X < b.X }
	if !before(s["g1"], s["w1"]) || !before(s["w1"], s["free1"]) {
		t.Errorf("cluster order: g1 %v w1 %v free1 %v", s["g1"], s["w1"], s["free1"])
	}
	// Garden's five: four on its first row in deck order, the fifth on the
	// next row, centred.
	if s["g1"].Y != s["g4"].Y || s["g2"].X-s["g1"].X != CellW || s["g5"].Y != s["g1"].Y+CellH {
		t.Errorf("garden rows: %v %v %v %v", s["g1"], s["g2"], s["g4"], s["g5"])
	}
	if s["g5"].X != snap(s["g1"].X+1.5*CellW) {
		t.Errorf("short row not centred: g1 %v g5 %v", s["g1"], s["g5"])
	}
	if s["g3"].Project != "garden" || s["free1"].Project != "" {
		t.Errorf("project stamps: %+v %+v", s["g3"], s["free1"])
	}
}

func TestReadAddsOnly(t *testing.T) {
	p := mem(t)
	placed(t, p, deck("g1:Garden", "g2:Garden", "w1:Weather"), nil)
	before := p.Spots()
	told := 0
	p.OnChange(func() { told++ })
	// The same deck again: nothing changes, nothing is told.
	placed(t, p, deck("g1:Garden", "g2:Garden", "w1:Weather"), nil)
	if told != 0 {
		t.Error("placing nothing told")
	}
	// A new agent goes next to its project, nothing else moves.
	placed(t, p, deck("g1:Garden", "g2:Garden", "w1:Weather", "g3:Garden"), nil)
	after := p.Spots()
	for id, s := range before {
		if after[id] != s {
			t.Errorf("%s moved: %v -> %v", id, s, after[id])
		}
	}
	if g := after["g3"]; g.Y != before["g1"].Y || g.X != before["g2"].X+CellW {
		t.Errorf("g3 not next to garden: %v (g2 %v)", g, before["g2"])
	}
	// An agent missing from a read keeps its spot.
	placed(t, p, deck("g1:Garden"), nil)
	if _, ok := p.Spots()["w1"]; !ok {
		t.Error("a read removed w1's spot")
	}
	keepsAir(t, p.Spots())
}

func TestProjectChangeMoves(t *testing.T) {
	p := mem(t)
	placed(t, p, deck("g1:Garden", "g2:Garden", "w1:Weather", "w2:Weather"), nil)
	// Given another project, a tile the map placed moves beside it.
	placed(t, p, deck("g1:Garden", "g2:Weather", "w1:Weather", "w2:Weather"), nil)
	s := p.Spots()
	if g := s["g2"]; g.Project != "weather" || g.Hand || g.Y < s["w1"].Y || (g.X != s["w1"].X && g.X != s["w2"].X) {
		t.Errorf("g2 should sit with weather now: %+v (w1 %+v)", g, s["w1"])
	}
	keepsAir(t, s)
	// One dragged by hand stays where it was put: only a drag moves it.
	if err := p.Apply(Move{Nodes: map[string]Point{"g1": {3000, 3000}}}, nil); err != nil {
		t.Fatal(err)
	}
	dragged := p.Spots()["g1"]
	placed(t, p, deck("g1:Weather", "g2:Weather", "w1:Weather", "w2:Weather"), nil)
	if g := p.Spots()["g1"]; g != dragged {
		t.Errorf("a dragged tile moved with its project: %+v, want %+v", g, dragged)
	}
	// One laid out by Tidy up moves with its project, and stays laid out.
	all := deck("g1:Weather", "g2:Weather", "w1:Weather", "w2:Weather")
	if err := p.Apply(Move{Arrange: true}, all); err != nil {
		t.Fatal(err)
	}
	placed(t, p, deck("g1:Weather", "g2:Garden", "w1:Weather", "w2:Weather"), nil)
	if g := p.Spots()["g2"]; g.Project != "garden" || !g.Laid || g.Hand {
		t.Errorf("a laid out tile given another project: %+v", g)
	}
}

func TestFirstOfItsProjectGoesRight(t *testing.T) {
	p := mem(t)
	placed(t, p, deck("g1:Garden", "g2:Garden"), nil)
	placed(t, p, deck("g1:Garden", "g2:Garden", "n1:New"), nil)
	s := p.Spots()
	if s["n1"].X <= s["g2"].X+tile || s["n1"].Y != s["g1"].Y {
		t.Errorf("n1 should go past the right end: %+v", s)
	}
}

func TestApplyAndRemove(t *testing.T) {
	p := mem(t)
	placed(t, p, deck("g1:Garden", "g2:Garden"), nil)
	z := 2.0
	if err := p.Apply(Move{Zoom: &z, Center: &Point{10, 20}, Nodes: map[string]Point{"g1": {301, -7}, "new1": {0, 0}}}, deck("new1:Weather")); err != nil {
		t.Fatal(err)
	}
	s := p.Spots()
	if g := s["g1"]; !g.Hand || g.X != snap(301) || g.Y != snap(-7) || g.Project != "garden" {
		t.Errorf("drop: %+v", g)
	}
	if n := s["new1"]; !n.Hand || n.Project != "weather" {
		t.Errorf("drop for an agent with no spot: %+v", n)
	}
	m := placed(t, p, deck("g1:Garden"), nil)
	if m.Zoom != 2 || m.Center != (Point{10, 20}) {
		t.Errorf("view: %v %v", m.Zoom, m.Center)
	}
	p.Remove("g1")
	if _, ok := p.Spots()["g1"]; ok {
		t.Error("g1 kept after Remove")
	}
	for _, bad := range []Move{
		{Zoom: new(float64)},
		{Center: &Point{2e6, 0}},
		{Nodes: map[string]Point{"Bad ID": {}}},
		{Nodes: map[string]Point{"g2": {0, 9e9}}},
	} {
		if err := p.Apply(bad, nil); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestTidyUp(t *testing.T) {
	p := mem(t)
	agents := deck("g1:Garden", "g2:Garden", "g3:Garden", "w1:Weather", "w2:Weather")
	placed(t, p, agents, nil)
	laid := p.Spots()
	// g1 dragged onto where w1 sits; g3 dragged somewhere free.
	if err := p.Apply(Move{Nodes: map[string]Point{"g1": {laid["w1"].X, laid["w1"].Y}, "g3": {-2000, 0}}}, agents); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(Move{Arrange: true}, agents); err != nil {
		t.Fatal(err)
	}
	s := p.Spots()
	if s["g3"].X != snap(-2000) || !s["g3"].Hand {
		t.Errorf("Tidy up moved a dragged tile: %+v", s["g3"])
	}
	keepsAir(t, s)
	// Re-arrange all: every tile back in order, none dragged, each laid out
	// because you asked (Laid).
	if err := p.Apply(Move{Arrange: true, All: true}, agents); err != nil {
		t.Fatal(err)
	}
	for id, sp := range p.Spots() {
		want := laid[id]
		want.Laid = true
		if sp != want {
			t.Errorf("Re-arrange all: %s at %+v, laid out at %+v", id, sp, laid[id])
		}
	}
}

// A tile Tidy up moves off a dragged one keeps a grid step of air to it, as
// a drop does: never flush beside it, where a line can't pass.
func TestTidyUpKeepsAir(t *testing.T) {
	agents := deck("boss", "g1:Garden", "g2:Garden", "g3:Garden", "r1:Recipes", "r2:Recipes", "w1:Weather")
	for dx := -2 * CellW; dx <= 2*CellW; dx += unit {
		for dy := -CellH; dy <= CellH; dy += unit {
			p := mem(t)
			placed(t, p, agents, nil)
			r1 := p.Spots()["r1"]
			if err := p.Apply(Move{Nodes: map[string]Point{"g1": {r1.X + dx, r1.Y + dy}}}, agents); err != nil {
				t.Fatal(err)
			}
			if err := p.Apply(Move{Arrange: true}, agents); err != nil {
				t.Fatal(err)
			}
			s := p.Spots()
			onGrid(t, s)
			keepsAir(t, s)
			if t.Failed() {
				t.Fatalf("g1 dragged to r1 %+v", Point{dx, dy})
			}
		}
	}
}

// A new agent's spot keeps the same air from every tile as a drop: a grid
// step, below as well as beside (a quarter row, 18, came out as 22 on the grid).
func TestNewAgentKeepsAir(t *testing.T) {
	spots := map[string]Spot{"g1": {X: 12, Y: 12, Project: "garden"}, "w1": {X: 12, Y: 372, Project: "weather"}}
	q := nearProject(spots, "garden")
	spots["g2"] = Spot{X: q.X, Y: q.Y, Project: "garden"}
	keepsAir(t, spots)
	onGrid(t, spots)
}

// When every tile of a project was placed by hand, a new agent of it still
// goes next to them, not past the right end of the map.
func TestNewAgentBesideHandPlacedProject(t *testing.T) {
	p := mem(t)
	agents := deck("g1:Garden", "g2:Garden", "r1:Recipes", "r2:Recipes", "w1:Weather")
	placed(t, p, agents, nil)
	if err := p.Apply(Move{Nodes: map[string]Point{"g1": {-600, 300}, "g2": {-456, 300}}}, agents); err != nil {
		t.Fatal(err)
	}
	placed(t, p, append(agents, Agent{ID: "g3", Project: "Garden"}), nil)
	s := p.Spots()
	g3 := s["g3"]
	near := false
	for _, id := range []string{"g1", "g2"} {
		if math.Abs(g3.X-s[id].X) <= CellW && math.Abs(g3.Y-s[id].Y) <= CellH {
			near = true
		}
	}
	if !near {
		t.Errorf("g3 at %+v, not next to g1 %+v or g2 %+v", g3, s["g1"], s["g2"])
	}
	keepsAir(t, s)
	onGrid(t, s)
}

// together fails when another tile sits inside the box round a project's
// tiles (a rect from the first's top-left to the last's bottom-right).
func together(t *testing.T, spots map[string]Spot, ids ...string) {
	t.Helper()
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, id := range ids {
		s := spots[id]
		x0, y0, x1, y1 = math.Min(x0, s.X), math.Min(y0, s.Y), math.Max(x1, s.X+tile), math.Max(y1, s.Y+tile)
	}
	for id, s := range spots {
		if !slices.Contains(ids, id) && s.X < x1 && s.X+tile > x0 && s.Y < y1 && s.Y+tile > y0 {
			t.Errorf("%s at %v sits between %v", id, s, ids)
		}
	}
	if x1-x0 > float64(len(ids))*CellW || y1-y0 > float64(len(ids))*CellH {
		t.Errorf("%v spread over %v by %v", ids, x1-x0, y1-y0)
	}
}

// Tidy up after a project is renamed: its tiles, moved off by the rename,
// go back as one group, not split round another project's tiles. The fleet
// is the demo deck's, every tile placed.
func TestTidyUpKeepsAProjectTogether(t *testing.T) {
	p := mem(t)
	fleet := map[string]Point{
		"bs": {-564, 12}, "gl": {-132, 12},
		"ga": {-348, 204}, "gd": {-204, 204}, "ge": {-60, 204}, "gm": {84, 204},
		"gs": {-276, 396}, "gq": {-132, 396}, "gp": {12, 396},
		"rb": {372, 12}, "rs": {372, 204},
		"wl": {-60, 684}, "wf": {-132, 876}, "wc": {12, 876},
	}
	agents := deck("bs", "gl:Garden app", "ga:Garden app", "gd:Garden app", "ge:Garden app", "gm:Garden app", "gs:Garden app", "gq:Garden app", "gp:Garden app",
		"rb:Recipe book", "rs:Recipe book", "wl:Weather station", "wf:Weather station", "wc:Weather station")
	placed(t, p, agents, nil)
	if err := p.Apply(Move{Nodes: fleet}, agents); err != nil {
		t.Fatal(err)
	}
	// Tidy up on the fleet moves nothing.
	if err := p.Apply(Move{Arrange: true}, agents); err != nil {
		t.Fatal(err)
	}
	for id, s := range p.Spots() {
		if (Point{s.X, s.Y}) != fleet[id] {
			t.Errorf("Tidy up moved %s from %v to %v", id, fleet[id], s)
		}
	}
	for i := range agents {
		if agents[i].Project == "Recipe book" {
			agents[i].Project = "Recipe cards"
		}
	}
	placed(t, p, agents, nil)
	if err := p.Apply(Move{Arrange: true}, agents); err != nil {
		t.Fatal(err)
	}
	s := p.Spots()
	together(t, s, "rb", "rs")
	keepsAir(t, s)
	onGrid(t, s)
}

func TestLines(t *testing.T) {
	p := mem(t)
	m := placed(t, p, deck("a1", "b1", "c1"), []links.Pair{{"a1", "b1"}, {"b1", "gone1"}, {"a1", "c1"}})
	if got := fmt.Sprint(m.Lines); got != "[[a1 b1] [a1 c1]]" {
		t.Errorf("lines: %s", got)
	}
}

// A read shows where Place will put a new agent, a moved project or an
// imported spot, and changes nothing: Place then saves exactly that.
func TestMapShowsWithoutPlacing(t *testing.T) {
	p := mem(t)
	told := 0
	p.OnChange(func() { told++ })
	agents := deck("g1:Garden", "w1:Weather", "free1")
	first := p.Map(agents, nil)
	if len(p.Spots()) != 0 || told != 0 {
		t.Fatalf("a read placed: %v, told %d", p.Spots(), told)
	}
	placed(t, p, agents, nil)
	if got := p.Map(agents, nil); fmt.Sprint(got) != fmt.Sprint(first) || told != 1 {
		t.Errorf("read %v, placed %v, told %d", first, got, told)
	}
	// A new agent and a project change, read then placed.
	more := deck("g1:Weather", "w1:Weather", "free1", "g2:Garden")
	before := p.Spots()
	shown := p.Map(more, nil)
	if fmt.Sprint(p.Spots()) != fmt.Sprint(before) || told != 1 {
		t.Fatalf("a read changed the spots")
	}
	if got := placed(t, p, more, nil); fmt.Sprint(got) != fmt.Sprint(shown) {
		t.Errorf("shown %v, placed %v", shown, got)
	}
	// A project change alone: the read shows the tile beside its new
	// project before the deck moves it there.
	moved := deck("g1:Garden", "w1:Weather", "free1", "g2:Garden")
	before = p.Spots()
	shown = p.Map(moved, nil)
	if fmt.Sprint(p.Spots()) != fmt.Sprint(before) {
		t.Fatal("a read moved a tile")
	}
	if shown.Nodes[0] == (Node{ID: "g1", X: before["g1"].X, Y: before["g1"].Y}) {
		t.Errorf("the read shows g1 where it was, not beside Garden: %+v", shown.Nodes[0])
	}
	if got := placed(t, p, moved, nil); fmt.Sprint(got) != fmt.Sprint(shown) {
		t.Errorf("shown %v, placed %v", shown, got)
	}
}

func TestPositionsReload(t *testing.T) {
	saved := 0
	p := New(func([]byte) error { saved++; return nil })
	told := 0
	p.OnChange(func() { told++ })
	gen := p.Gen()
	raw := []byte(`{"version": 1, "zoom": 2, "center": {"x": 5, "y": 5}, "agents": {"k1": {"x": 12, "y": 12, "hand": true}}}`)
	if err := p.Reload(func() ([]byte, error) { return raw, nil }); err != nil {
		t.Fatal(err)
	}
	if s := p.Spots()["k1"]; !s.Hand || told != 1 || saved != 0 || p.Gen() == gen {
		t.Fatalf("after Reload: %+v told %d saved %d", s, told, saved)
	}
	_ = p.Reload(func() ([]byte, error) { return raw, nil })
	if told != 1 {
		t.Fatal("told for a Reload that changed nothing")
	}
	if err := p.Reload(func() ([]byte, error) { return []byte(`{"version": 9}`), nil }); err != ErrNotPositions {
		t.Fatalf("another version: %v", err)
	}
}

// A tile placed by hand in a project stays where it is while its agent
// shows no project: at start the project list may not be read yet, and a
// project that is gone leaves the tile where it was put. Nor does a change
// to another project: only a drag moves a tile placed by hand.
func TestHandTileStaysWhileTheProjectIsUnknown(t *testing.T) {
	p := mem(t)
	agents := deck("g1:Garden", "g2:Garden", "r1:Recipes")
	placed(t, p, agents, nil)
	if err := p.Apply(Move{Nodes: map[string]Point{"g1": {-600, 300}}}, agents); err != nil {
		t.Fatal(err)
	}
	want := p.Spots()["g1"]
	unknown := deck("g1:", "g2:", "r1:")
	if m := p.Map(unknown, nil); m.Nodes[0].X != want.X || m.Nodes[0].Y != want.Y {
		t.Errorf("shown at %+v while the project is unknown, want %+v", m.Nodes[0], want)
	}
	if err := p.Place(unknown); err != nil {
		t.Fatal(err)
	}
	if got := p.Spots()["g1"]; got != want {
		t.Fatalf("g1 moved while its project was unknown: %+v, want %+v", got, want)
	}
	// Moved to another project, a tile placed by hand still stays: only
	// another drag moves it.
	if err := p.Place(deck("g1:Recipes", "g2:Garden", "r1:Recipes")); err != nil {
		t.Fatal(err)
	}
	if got := p.Spots()["g1"]; got != want {
		t.Fatalf("g1 moved with its project: %+v, want %+v", got, want)
	}
}
