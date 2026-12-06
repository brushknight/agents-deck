package agentmap

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

var t0 = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func agent(id string, rank int, project string) model.Agent {
	a := model.Agent{ID: id, Rank: rank, Status: model.Idle}
	if project != "" {
		a.Project = &model.Project{ID: "p-" + strings.ToLower(project), Name: project}
	}
	return a
}

func projects(agents []model.Agent) map[string]string {
	out := map[string]string{}
	for _, a := range agents {
		if a.Project != nil {
			out[a.ID] = a.Project.Name
		}
	}
	return out
}

func TestBuildLines(t *testing.T) {
	agents := []model.Agent{agent("a1", 50, ""), agent("b2", 80, "Garden"), agent("c3", 50, "garden"), agent("d4", 30, "Pond")}
	agents[3].Stuck = true
	agents[2].Status = model.Error
	pairs := []links.Pair{{"a1", "b2"}, {"a1", "c3"}, {"c3", "d4"}, {"d4", "zz"}}
	m := Build(agents, pairs, "Desk")
	// Higher rank first; equal ranks smaller id first; a link to an agent
	// not on the map has no line.
	if got := fmt.Sprint(m.Lines); got != "[[b2 a1] [a1 c3] [c3 d4]]" {
		t.Errorf("lines: %s", got)
	}
	if len(m.Groups) != 2 || m.Groups[0].Project != "Garden" || m.Groups[1].Project != "Pond" {
		t.Errorf("groups: %+v", m.Groups)
	}
	if fmt.Sprint(m.Problems.Stuck, m.Problems.Error) != "[d4] [c3]" || m.Nodes[1].Rank != 80 || !m.Nodes[3].Stuck {
		t.Errorf("problems %+v nodes %+v", m.Problems, m.Nodes)
	}
	raw, _ := json.Marshal(Build(nil, nil, "Desk"))
	if string(raw) != `{"view":{"name":"Desk","zoom":1,"center":{"x":0,"y":0},"arranged":0},"nodes":[],"groups":[],"lines":[],"traffic":[],"problems":{"stuck":[],"error":[]}}` {
		t.Errorf("empty map: %s", raw)
	}
}

func place(t *testing.T, v *Views, view string, agents []model.Agent, pairs []links.Pair, now time.Time) Map {
	t.Helper()
	m := Build(agents, pairs, view)
	deck := map[string]bool{}
	for _, a := range agents {
		deck[a.ID] = true
	}
	v.Place(view, &m, projects(agents), deck, now)
	return m
}

func spots(m Map) map[string]Point {
	out := map[string]Point{}
	for _, n := range m.Nodes {
		out[n.ID] = Point{n.X, n.Y}
	}
	return out
}

// The first open groups by project, highest rank first and a rank a row,
// on the grid, with a frame per project; nothing overlaps.
func TestArrangeByProject(t *testing.T) {
	v, _ := OpenViews("")
	agents := []model.Agent{agent("g1", 50, "Garden"), agent("g2", 90, "Garden"), agent("p1", 50, "Pond"), agent("n1", 50, ""), agent("n2", 70, "")}
	for i := range 6 {
		agents = append(agents, agent(fmt.Sprintf("g%d", i+3), 40, "Garden"))
	}
	m := place(t, v, "Desk", agents, nil, t0)
	at := spots(m)
	// Each rank on rows of its own, a short row centred, four columns at
	// most: g2 (90) alone on top, g1 (50) under it, then the six at 40 in a
	// row of four and a centred row of two.
	if at["g1"].Y != at["g2"].Y+CellH || at["g1"].X != at["g2"].X {
		t.Errorf("a rank a row, centred: g2 %v g1 %v", at["g2"], at["g1"])
	}
	if at["g3"].Y != at["g2"].Y+2*CellH || at["g6"].Y != at["g3"].Y || at["g6"].X != at["g3"].X+3*CellW {
		t.Errorf("the 40s' first row: g3 %v g6 %v", at["g3"], at["g6"])
	}
	if at["g7"].Y != at["g3"].Y+CellH || at["g7"].X != at["g3"].X+CellW {
		t.Errorf("the short row is centred: g7 %v g3 %v", at["g7"], at["g3"])
	}
	if at["g2"].X != at["g3"].X+1.5*CellW {
		t.Errorf("g2 centred over the cluster: %v %v", at["g2"], at["g3"])
	}
	if n1, n2 := at["n1"], at["n2"]; !(n2.Y < n1.Y || n2.Y == n1.Y && n2.X < n1.X) {
		t.Errorf("no-project block highest rank first: %v %v", at["n2"], at["n1"])
	}
	seen := map[Point]string{}
	for id, p := range at {
		if math.Mod(p.X+tile/2, unit) != 0 || math.Mod(p.Y+tile/2, unit) != 0 {
			t.Errorf("%s off the grid: %v", id, p)
		}
		for o, oid := range seen {
			if math.Abs(o.X-p.X) < tile && math.Abs(o.Y-p.Y) < tile {
				t.Errorf("%s overlaps %s", id, oid)
			}
		}
		seen[p] = id
	}
	if len(m.Groups) != 2 {
		t.Fatalf("frames: %+v", m.Groups)
	}
	g := m.Groups[0]
	for _, id := range []string{"g1", "g2", "g8"} {
		if p := at[id]; p.X < g.X || p.Y < g.Y || p.X+tile > g.X+g.W || p.Y+tile > g.Y+g.H {
			t.Errorf("%s outside Garden's frame %+v: %v", id, g, p)
		}
	}
	if m.View.Arranged != arrangeVersion {
		t.Errorf("arranged %d", m.View.Arranged)
	}
}

// Clusters go by their highest rank: a top agent with no project sits in the
// first row, above the projects it is linked with.
func TestArrangeHighestFirst(t *testing.T) {
	v, _ := OpenViews("")
	agents := []model.Agent{agent("g1", 70, "Garden"), agent("g2", 50, "Garden"), agent("p1", 50, "Pond"), agent("boss", 90, "")}
	for i := range 12 {
		agents = append(agents, agent(fmt.Sprintf("p%d", i+2), 50, "Pond"))
	}
	at := spots(place(t, v, "Desk", agents, nil, t0))
	if at["boss"].Y >= at["p1"].Y || at["boss"].Y > at["g1"].Y {
		t.Errorf("boss %v not above Garden %v and Pond %v", at["boss"], at["g1"], at["p1"])
	}
}

// A link or rank change moves nothing; a second read writes nothing; a new
// agent arranges what nobody moved by hand, and a dragged tile stays.
func TestPlaceKeeps(t *testing.T) {
	path := filepath.Join(t.TempDir(), ViewsFile)
	v, err := OpenViews(path)
	if err != nil {
		t.Fatal(err)
	}
	agents := []model.Agent{agent("a1", 50, "Garden"), agent("b2", 50, "Garden"), agent("c3", 50, "")}
	first := spots(place(t, v, "Desk", agents, nil, t0))
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("saved: %v %v", fi, err)
	}
	stamp := func() time.Time { fi, _ := os.Stat(path); return fi.ModTime() }
	before := stamp()
	time.Sleep(20 * time.Millisecond)
	agents[1].Rank = 90 // a rank change
	again := spots(place(t, v, "Desk", agents, []links.Pair{{"a1", "b2"}}, t0.Add(time.Minute)))
	if fmt.Sprint(again) != fmt.Sprint(first) {
		t.Errorf("a rank or link change moved tiles:\n%v\n%v", first, again)
	}
	if !stamp().Equal(before) {
		t.Error("a read that changed nothing wrote the file")
	}
	// Drag c3, then a new agent: c3 stays where it was dropped.
	if err := v.Apply("Desk", Move{Nodes: map[string]Point{"c3": {X: 2000, Y: 1000}}}, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	dropped := spots(place(t, v, "Desk", agents, nil, t0.Add(3*time.Minute)))["c3"]
	agents = append(agents, agent("d4", 50, "Garden"))
	m := place(t, v, "Desk", agents, nil, t0.Add(4*time.Minute))
	if at := spots(m); at["c3"] != dropped || at["d4"] == (Point{}) && at["a1"] == (Point{}) {
		t.Errorf("after a new agent: %v (c3 was dropped at %v)", at, dropped)
	}
	// Read back from disk.
	v2, err := OpenViews(path)
	if err != nil || !v2.Get("Desk").Nodes["c3"].Hand {
		t.Errorf("reopened: %+v %v", v2.Get("Desk").Nodes["c3"], err)
	}
}

// A view from the team builds (arrangement 10 or older) is arranged again
// once: automatic spots go, dragged ones stay, and it opens fitted.
func TestMigrateFromTeams(t *testing.T) {
	path := filepath.Join(t.TempDir(), ViewsFile)
	old := `{"version": 1, "views": {"Desk": {"zoom": 2, "center": {"x": 500, "y": 9}, "arranged": 10,
	  "nodes": {"a1": {"x": 4980, "y": 4980, "at": "2026-01-01T00:00:00Z", "parent": "x", "tree": true},
	            "b2": {"x": 708, "y": 900, "at": "2026-01-01T00:00:00Z", "hand": true, "lead": true}}, "groups": {}}}}`
	os.WriteFile(path, []byte(old), 0o600)
	v, err := OpenViews(path)
	if err != nil {
		t.Fatal(err)
	}
	m := place(t, v, "Desk", []model.Agent{agent("a1", 50, ""), agent("b2", 50, "")}, nil, t0)
	at := spots(m)
	if at["b2"] != (Point{708, 900}) || at["a1"] == (Point{4980, 4980}) || m.View.Zoom != 1 || m.View.Center != (Point{}) {
		t.Errorf("migrated: %v zoom %v centre %v", at, m.View.Zoom, m.View.Center)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), `"parent"`) || strings.Contains(string(raw), `"tree"`) {
		t.Errorf("team stamps kept:\n%s", raw)
	}
}

func TestApplyChecks(t *testing.T) {
	v, _ := OpenViews("")
	z := 50.0
	for name, c := range map[string]struct {
		view string
		m    Move
	}{
		"bad view": {"../x", Move{}},
		"bad id":   {"Desk", Move{Nodes: map[string]Point{"No Id": {}}}},
		"off map":  {"Desk", Move{Nodes: map[string]Point{"a1": {X: 2e6}}}},
		"zoom":     {"Desk", Move{Zoom: &z}},
		"group":    {"Desk", Move{Groups: map[string]GroupMove{"Garden": {W: 0, H: 10}}}},
	} {
		if err := v.Apply(c.view, c.m, t0); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// Tidy up drops automatic spots only; Re-arrange all drops dragged ones too.
	agents := []model.Agent{agent("a1", 50, ""), agent("b2", 50, "")}
	place(t, v, "Desk", agents, nil, t0)
	v.Apply("Desk", Move{Nodes: map[string]Point{"a1": {X: 3000, Y: 3000}}}, t0.Add(time.Second))
	v.Apply("Desk", Move{Arrange: true}, t0.Add(2*time.Second))
	if l := v.Get("Desk"); !l.Nodes["a1"].Hand || len(l.Nodes) != 1 || !l.Rearrange {
		t.Errorf("tidy up: %+v", l)
	}
	v.Apply("Desk", Move{Arrange: true, All: true}, t0.Add(3*time.Second))
	if l := v.Get("Desk"); len(l.Nodes) != 0 {
		t.Errorf("re-arrange all: %+v", l.Nodes)
	}
	if at := spots(place(t, v, "Desk", agents, nil, t0.Add(4*time.Second))); at["a1"].X > 1000 {
		t.Errorf("a1 not back in the layout: %v", at)
	}
}
