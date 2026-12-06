package teams

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

var t0 = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func TestMoveCheck(t *testing.T) {
	good := Move{Zoom: ptr(2.0), Center: &Point{1, 2}, Nodes: map[string]Point{"k3f9a2": {10, 20}}, Groups: map[string]GroupMove{"Garden app": {0, 0, 500, 300}}}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]Move{
		"zoom":      {Zoom: ptr(9.0)},
		"no zoom":   {Zoom: ptr(0.0)},
		"far":       {Nodes: map[string]Point{"k3f9a2": {2e6, 0}}},
		"nan":       {Nodes: map[string]Point{"k3f9a2": {math.NaN(), 0}}},
		"bad id":    {Nodes: map[string]Point{"Bad Id": {1, 1}}},
		"no width":  {Groups: map[string]GroupMove{"Garden app": {0, 0, 0, 10}}},
		"no name":   {Groups: map[string]GroupMove{" ": {0, 0, 10, 10}}},
		"inf group": {Groups: map[string]GroupMove{"g": {math.Inf(1), 0, 10, 10}}},
	} {
		if m.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestViewsApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", ViewsFile)
	v, err := OpenViews(path)
	if err != nil {
		t.Fatal(err)
	}
	ch, stop := v.Subscribe()
	defer stop()
	if err := v.Apply("Wall", Move{Zoom: ptr(0.5), Arranged: arrangeVersion, Nodes: map[string]Point{"k3f9a2": {108, 60}}, Groups: map[string]GroupMove{"Garden App": {0, 0, 600, 400}}}, t0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("no change event")
	}
	// The latest move wins: an older one doesn't undo it.
	_ = v.Apply("Wall", Move{Nodes: map[string]Point{"k3f9a2": {1, 1}, "m7q2xd": {300, 12}}}, t0.Add(-time.Minute))
	l := v.Get("Wall")
	if s := l.Nodes["k3f9a2"]; s.X != 108 || !s.At.Equal(t0) || l.Nodes["m7q2xd"].X != 300 || l.Zoom != 0.5 {
		t.Errorf("layout: %+v", l)
	}
	if g := l.Groups["garden app"]; g.Project != "Garden App" || g.W != 600 {
		t.Errorf("group: %+v", g)
	}
	if v.Get("Desk").Zoom != 1 {
		t.Error("an unknown view opens at zoom 1")
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	again, err := OpenViews(path)
	if err != nil || again.Get("Wall").Nodes["k3f9a2"].X != 108 {
		t.Errorf("reopened: %v %+v", err, again.Get("Wall"))
	}
	if v.Apply("no/slash", Move{}, t0) == nil {
		t.Error("a bad view name was saved")
	}
	for i := range MaxViews {
		_ = v.Apply("V"+strings.Repeat("x", i), Move{}, t0)
	}
	if v.Apply("One too many", Move{}, t0) == nil {
		t.Error("more than MaxViews views")
	}
	_ = os.WriteFile(path, []byte("{"), 0o600)
	if _, err := OpenViews(path); err == nil {
		t.Error("a broken file opened quietly")
	}
}

func TestViewsPlace(t *testing.T) {
	v, _ := OpenViews("")
	garden := &model.Project{ID: "p1", Name: "Garden app"}
	agents := []model.Agent{{ID: "lead01", Project: garden}, {ID: "eng001", Project: garden}, {ID: "eng002", Project: garden},
		{ID: "eng003", Project: garden}, {ID: "eng004", Project: garden}, {ID: "solo01"}}
	project := map[string]string{}
	for _, a := range agents {
		if a.Project != nil {
			project[a.ID] = a.Project.Name
		}
	}
	// Someone dragged eng002, to a free spot (one on another tile wouldn't hold).
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"eng002": {groupPad + 3*CellW, groupHead + 3*CellH}}}, t0)
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, project, t0)
	if len(m.Groups) != 1 {
		t.Fatalf("groups: %+v", m.Groups)
	}
	g := m.Groups[0]
	at := map[string]Point{}
	for _, n := range m.Nodes {
		at[n.ID] = Point{n.X, n.Y}
	}
	for id, p := range at {
		if id == "eng002" { // moved by hand: it may sit on anything
			continue
		}
		for other, q := range at {
			if other != "eng002" && id < other && math.Abs(p.X-q.X) < CellW && math.Abs(p.Y-q.Y) < CellH {
				t.Errorf("%s and %s overlap: %v %v", id, other, p, q)
			}
		}
		if project[id] != "" && (p.X < g.X || p.X+tile > g.X+g.W+1 || p.Y < g.Y || p.Y+tile > g.Y+g.H+1) {
			t.Errorf("%s at %v is outside its group %+v", id, p, g)
		}
	}
	if at["eng002"] != snapPoint(Point{groupPad + 3*CellW, groupHead + 3*CellH}) {
		t.Errorf("the dragged node moved: %v", at["eng002"])
	}
	// A new agent arranges again; the dragged node stays.
	m2 := BuildMap(Empty(), append(agents, model.Agent{ID: "eng005", Project: garden}), "Desk")
	project["eng005"] = "Garden app"
	v.Place("Desk", &m2, project, t0.Add(time.Hour))
	for _, n := range m2.Nodes {
		if n.ID == "eng002" && (Point{n.X, n.Y}) != at["eng002"] {
			t.Errorf("the dragged node moved to %v", Point{n.X, n.Y})
		}
	}
}

// TestViewsZoomNeedsItsArrangement: a zoom saved for an older arrangement (a
// page left open across an upgrade) doesn't come back over the fitted view.
func TestViewsZoomNeedsItsArrangement(t *testing.T) {
	v, _ := OpenViews("")
	if err := v.Apply("Desk", Move{Zoom: ptr(1.49), Center: &Point{5, 5}, Arranged: arrangeVersion - 1}, t0); err != nil {
		t.Fatal(err)
	}
	if l := v.Get("Desk"); l.Zoom != 1 || l.Center != (Point{}) {
		t.Errorf("an old arrangement's zoom stuck: %v at %v", l.Zoom, l.Center)
	}
	_ = v.Apply("Desk", Move{Zoom: ptr(0.7), Arranged: arrangeVersion}, t0.Add(time.Minute))
	if l := v.Get("Desk"); l.Zoom != 0.7 {
		t.Errorf("the current arrangement's zoom didn't stick: %v", l.Zoom)
	}
}

// TestViewsArrangeAll: Re-arrange all lets go of the spots and frames moved
// by hand too; plain Re-arrange keeps them.
func TestViewsArrangeAll(t *testing.T) {
	v, _ := OpenViews("")
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"k3f9a2": {100, 50}}, Groups: map[string]GroupMove{"Garden": {0, 0, 600, 400}}}, t0)
	_ = v.Apply("Desk", Move{Arrange: true}, t0.Add(time.Minute))
	if l := v.Get("Desk"); len(l.Nodes) != 1 || len(l.Groups) != 1 {
		t.Fatalf("plain re-arrange dropped hand spots: %d nodes, %d groups", len(l.Nodes), len(l.Groups))
	}
	_ = v.Apply("Desk", Move{Arrange: true, All: true}, t0.Add(2*time.Minute))
	if l := v.Get("Desk"); len(l.Nodes) != 0 || len(l.Groups) != 0 {
		t.Errorf("re-arrange all kept %d spots and %d frames", len(l.Nodes), len(l.Groups))
	}
}
