package agentmap

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

func show(v *Views, view string, agents []model.Agent, now time.Time) map[string]Point {
	m := Build(agents, nil, view)
	v.Show(view, &m, projects(agents), now)
	return spots(m)
}

func garden() []model.Agent {
	return []model.Agent{agent("g1", 80, "Garden"), agent("g2", 50, "Garden"), agent("g3", 50, "Garden"), agent("p1", 50, "Pond"), agent("n1", 50, "")}
}

func sameExcept(t *testing.T, before, after map[string]Point, moved ...string) {
	t.Helper()
	skip := map[string]bool{}
	for _, id := range moved {
		skip[id] = true
	}
	for id, p := range before {
		if !skip[id] && after[id] != p {
			t.Errorf("%s moved: %v -> %v", id, p, after[id])
		}
	}
}

// A new agent lands on the free cell next to its project's tiles, in a
// column the project uses, never above its top row; nothing else moves.
func TestNewAgentNearProject(t *testing.T) {
	v, _ := OpenViews("")
	agents := garden()
	before := spots(place(t, v, "Desk", agents, nil, t0))
	agents = append(agents, agent("g4", 50, "Garden"))
	after := spots(place(t, v, "Desk", agents, nil, t0.Add(time.Minute)))
	sameExcept(t, before, after, "g4")
	g4 := after["g4"]
	next := false
	for _, id := range []string{"g1", "g2", "g3"} {
		b := before[id]
		next = next || abs(int(g4.X-b.X)) <= int(colStep) && abs(int(g4.Y-b.Y)) <= int(rowStep)
	}
	// g1 (80) has the top row to itself; g4 goes under g2, the first
	// column Garden's rank-50 row uses.
	if !next || g4.Y < before["g1"].Y || g4 != (Point{before["g2"].X, before["g2"].Y + rowStep}) {
		t.Errorf("g4 at %v, not next to Garden's tiles %v %v %v", g4, before["g1"], before["g2"], before["g3"])
	}
	// With room below, it grows down a column Garden uses.
	v2, _ := OpenViews("")
	solo := []model.Agent{agent("g1", 50, "Garden"), agent("g2", 50, "Garden")}
	b2 := spots(place(t, v2, "Desk", solo, nil, t0))
	solo = append(solo, agent("g3", 50, "Garden"))
	if g3 := spots(place(t, v2, "Desk", solo, nil, t0.Add(time.Minute)))["g3"]; g3 != (Point{b2["g1"].X, b2["g1"].Y + rowStep}) {
		t.Errorf("g3 at %v, not under g1 %v", g3, b2["g1"])
	}
	// No project: next to the agents with no project. A new project's first
	// agent: past the right end of the map.
	agents = append(agents, agent("n2", 50, ""), agent("l1", 50, "Lake"))
	after2 := spots(place(t, v, "Desk", agents, nil, t0.Add(2*time.Minute)))
	sameExcept(t, after, after2, "n2", "l1")
	if d := after2["n2"]; abs(int(d.X-after["n1"].X)) > int(colStep) && abs(int(d.Y-after["n1"].Y)) > int(rowStep) {
		t.Errorf("n2 at %v, far from n1 %v", d, after["n1"])
	}
	right := 0.0
	for _, p := range after {
		right = max(right, p.X)
	}
	if after2["l1"].X <= right {
		t.Errorf("l1 at %v, not past the right end (%v)", after2["l1"], right)
	}
}

// A project change moves a tile nobody dragged next to its new project,
// once; a dragged tile stays.
func TestProjectChange(t *testing.T) {
	v, _ := OpenViews("")
	agents := garden()
	before := spots(place(t, v, "Desk", agents, nil, t0))
	agents[1].Project = &model.Project{ID: "p-pond", Name: "Pond"} // g2 to Pond
	after := spots(place(t, v, "Desk", agents, nil, t0.Add(time.Minute)))
	sameExcept(t, before, after, "g2")
	if after["g2"] == before["g2"] {
		t.Error("g2 didn't move to Pond")
	}
	if again := spots(place(t, v, "Desk", agents, nil, t0.Add(2*time.Minute))); again["g2"] != after["g2"] {
		t.Error("g2 moved twice")
	}
	// Dragged, then moved to another project: it moves too, next to the
	// agents with no project, and is no longer a dragged tile.
	v.Apply("Desk", Move{Nodes: map[string]Point{"g3": {X: 3000, Y: 3000}}}, t0.Add(3*time.Minute))
	dropped := spots(place(t, v, "Desk", agents, nil, t0.Add(4*time.Minute)))
	agents[2].Project = nil
	moved := spots(place(t, v, "Desk", agents, nil, t0.Add(5*time.Minute)))
	sameExcept(t, dropped, moved, "g3")
	n1, g3 := moved["n1"], moved["g3"]
	if math.Abs(g3.X-n1.X) > colStep || math.Abs(g3.Y-n1.Y) > rowStep {
		t.Errorf("dragged g3 didn't move next to n1: %v, n1 %v", g3, n1)
	}
	if v.Get("Desk").Nodes["g3"].Hand {
		t.Error("g3 still marked dragged after it moved")
	}
}

// A tile dragged far from its project doesn't pull new agents after it.
func TestFarDragNoAnchor(t *testing.T) {
	v, _ := OpenViews("")
	agents := garden()
	before := spots(place(t, v, "Desk", agents, nil, t0))
	v.Apply("Desk", Move{Nodes: map[string]Point{"g3": {X: 6000, Y: 6000}}}, t0.Add(time.Minute))
	agents = append(agents, agent("g4", 50, "Garden"))
	g4 := spots(place(t, v, "Desk", agents, nil, t0.Add(2*time.Minute)))["g4"]
	if g4.X > before["g1"].X+3*colStep || g4.Y > before["g1"].Y+3*rowStep {
		t.Errorf("g4 at %v followed the far drag", g4)
	}
}

// Reads that don't open the map never write; the open writes only what
// changed, and forgets agents gone from the deck (dragged ones after 30
// days).
func TestOpenSavesReadsDont(t *testing.T) {
	path := filepath.Join(t.TempDir(), ViewsFile)
	v, _ := OpenViews(path)
	agents := garden()
	show(v, "Desk", agents, t0)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a read wrote the file: %v", err)
	}
	place(t, v, "Desk", agents, nil, t0)
	fi, _ := os.Stat(path)
	time.Sleep(20 * time.Millisecond)
	shown := show(v, "Desk", append(agents, agent("g4", 50, "Garden")), t0.Add(time.Minute))
	if fi2, _ := os.Stat(path); !fi2.ModTime().Equal(fi.ModTime()) {
		t.Error("a read with a new agent wrote the file")
	}
	if _, ok := v.Get("Desk").Nodes["g4"]; ok || shown["g4"] == (Point{}) && shown["g1"] == (Point{}) {
		t.Errorf("read: g4 saved or not shown: %v", shown)
	}
	opened := spots(place(t, v, "Desk", append(agents, agent("g4", 50, "Garden")), nil, t0.Add(time.Minute)))
	if opened["g4"] != shown["g4"] {
		t.Errorf("the open put g4 elsewhere than the read showed: %v %v", opened["g4"], shown["g4"])
	}
	// Gone: n1 (automatic) goes at once; p1 (dragged) stays 30 days.
	v.Apply("Desk", Move{Nodes: map[string]Point{"p1": {X: 4000, Y: 0}}}, t0.Add(2*time.Minute))
	left := agents[:3]
	place(t, v, "Desk", left, nil, t0.Add(3*time.Minute))
	l := v.Get("Desk")
	if _, ok := l.Nodes["n1"]; ok {
		t.Error("n1 kept after it left")
	}
	if _, ok := l.Nodes["p1"]; !ok {
		t.Error("dragged p1 forgotten at once")
	}
	place(t, v, "Desk", left, nil, t0.Add(31*24*time.Hour))
	if _, ok := v.Get("Desk").Nodes["p1"]; ok {
		t.Error("dragged p1 kept past 30 days")
	}
	// A read never forgets anyone.
	v.Apply("Desk", Move{Nodes: map[string]Point{"g9": {X: 9000, Y: 0}}}, t0.Add(32*24*time.Hour))
	show(v, "Desk", left, t0.Add(100*24*time.Hour))
	if _, ok := v.Get("Desk").Nodes["g9"]; !ok {
		t.Error("a read forgot g9")
	}
}

// A read (or an open) after the full layout leaves two automatic tiles on
// each other as they are, spots byte for byte: only a full layout moves them
// apart. (The project's frame still follows its tiles.)
func TestReadLeavesOverlap(t *testing.T) {
	path := filepath.Join(t.TempDir(), ViewsFile)
	v, _ := OpenViews(path)
	agents := garden()
	place(t, v, "Desk", agents, nil, t0)
	l := v.Get("Desk")
	s := l.Nodes["g3"]
	s.X, s.Y = l.Nodes["g2"].X, l.Nodes["g2"].Y
	l.Nodes["g3"] = s
	raw, _ := json.Marshal(viewsDoc{Version: 1, Views: map[string]Layout{"Desk": l}})
	os.WriteFile(path, raw, 0o600)
	v, _ = OpenViews(path)
	show(v, "Desk", agents, t0.Add(time.Minute))
	place(t, v, "Desk", agents, nil, t0.Add(2*time.Minute))
	want, _ := json.Marshal(l.Nodes)
	if got, _ := json.Marshal(v.Get("Desk").Nodes); string(got) != string(want) {
		t.Errorf("an open moved the overlapping tiles:\n%s\n%s", want, got)
	}
}

// Tiles nobody dragged that overlap move apart; dragged tiles stay, even
// on each other.
func TestUnstack(t *testing.T) {
	l := Layout{Nodes: map[string]Spot{
		"a1": {X: 12, Y: 12, Hand: true},
		"b2": {X: 12, Y: 12, Hand: true},
		"c3": {X: 12, Y: 36},
		"d4": {X: 900, Y: 900},
	}, Groups: map[string]Frame{}}
	m := Build([]model.Agent{agent("c3", 50, ""), agent("a1", 50, ""), agent("b2", 50, ""), agent("d4", 50, "")}, nil, "Desk")
	if !unstack(&l, &m, t0) {
		t.Fatal("nothing moved")
	}
	if l.Nodes["a1"].X != 12 || l.Nodes["b2"].X != 12 || l.Nodes["d4"].X != 900 {
		t.Errorf("a kept tile moved: %+v", l.Nodes)
	}
	c := l.Nodes["c3"]
	if boxesMeet(Point{c.X, c.Y}, Point{12, 12}) {
		t.Errorf("c3 still on a1: %+v", c)
	}
}

// The upgrade from the team map: a dragged spot saved by arrangement 10 has
// no project stamp. With its agent in a project, it stays where it was, still
// dragged, on the open, the next read and the next open.
func TestUpgradeKeepsDragged(t *testing.T) {
	path := filepath.Join(t.TempDir(), ViewsFile)
	old := `{"version": 1, "views": {"Desk": {"zoom": 1, "center": {"x": 0, "y": 0}, "arranged": 10, "nodes": {
	  "g2": {"x": 2004, "y": 1236, "at": "2026-02-01T09:00:00Z", "hand": true},
	  "g1": {"x": 12, "y": 12, "at": "2026-02-01T09:00:00Z"}}}}}`
	os.WriteFile(path, []byte(old), 0o600)
	v, _ := OpenViews(path)
	want := v.Get("Desk").Nodes["g2"]
	agents := garden()
	check := func(when string, got map[string]Point) {
		t.Helper()
		s := v.Get("Desk").Nodes["g2"]
		if s.X != want.X || s.Y != want.Y || !s.At.Equal(want.At) || !s.Hand {
			t.Errorf("%s: dragged g2 changed: %+v, was %+v", when, s, want)
		}
		if got["g2"] != (Point{want.X, want.Y}) {
			t.Errorf("%s: g2 shown at %v", when, got["g2"])
		}
	}
	check("open", spots(place(t, v, "Desk", agents, nil, t0)))
	if s := v.Get("Desk").Nodes["g2"]; s.Project != "garden" {
		t.Errorf("g2 not stamped with its project: %+v", s)
	}
	stamped, _ := json.Marshal(v.Get("Desk").Nodes["g2"])
	check("read", show(v, "Desk", agents, t0.Add(time.Minute)))
	check("second open", spots(place(t, v, "Desk", agents, nil, t0.Add(2*time.Minute))))
	if again, _ := json.Marshal(v.Get("Desk").Nodes["g2"]); string(again) != string(stamped) {
		t.Errorf("g2's spot changed after the first open: %s -> %s", stamped, again)
	}
}
