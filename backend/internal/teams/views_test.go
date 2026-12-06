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
	if err := v.Apply("Wall", Move{Zoom: ptr(0.5), Nodes: map[string]Point{"k3f9a2": {100, 50}}, Groups: map[string]GroupMove{"Garden App": {0, 0, 600, 400}}}, t0); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("no change event")
	}
	// The latest move wins: an older one doesn't undo it.
	_ = v.Apply("Wall", Move{Nodes: map[string]Point{"k3f9a2": {1, 1}, "m7q2xd": {300, 0}}}, t0.Add(-time.Minute))
	l := v.Get("Wall")
	if s := l.Nodes["k3f9a2"]; s.X != 100 || !s.At.Equal(t0) || l.Nodes["m7q2xd"].X != 300 || l.Zoom != 0.5 {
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
	if err != nil || again.Get("Wall").Nodes["k3f9a2"].X != 100 {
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
	// Someone dragged eng002 to where the second cell would be.
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"eng002": {groupPad + CellW, groupHead}}}, t0)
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
		for other, q := range at {
			if id < other && math.Abs(p.X-q.X) < CellW && math.Abs(p.Y-q.Y) < CellH {
				t.Errorf("%s and %s overlap: %v %v", id, other, p, q)
			}
		}
		if project[id] != "" && (p.X < g.X || p.X+CellW > g.X+g.W+1 || p.Y < g.Y || p.Y+CellH > g.Y+g.H+1) {
			t.Errorf("%s at %v is outside its group %+v", id, p, g)
		}
	}
	if at["eng002"] != (Point{groupPad + CellW, groupHead}) {
		t.Errorf("the dragged node moved: %v", at["eng002"])
	}
	if at["solo01"].Y >= 0 {
		t.Errorf("an agent with no project sits in the groups: %v", at["solo01"])
	}
	// Placed spots are kept: a new agent doesn't move the others.
	m2 := BuildMap(Empty(), append(agents, model.Agent{ID: "eng005", Project: garden}), "Desk")
	project["eng005"] = "Garden app"
	v.Place("Desk", &m2, project, t0.Add(time.Hour))
	for _, n := range m2.Nodes {
		if p, ok := at[n.ID]; ok && (Point{n.X, n.Y}) != p {
			t.Errorf("%s moved from %v to %v", n.ID, p, Point{n.X, n.Y})
		}
	}
}
