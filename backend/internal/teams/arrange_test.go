package teams

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// fleet is n projects of size agents each (a lead and its members), under a
// top agent with no project.
func fleet(n, size int) ([]model.Agent, map[string]string) {
	agents := []model.Agent{{ID: "top001"}}
	project := map[string]string{}
	for p := range n {
		pr := &model.Project{ID: fmt.Sprintf("p%d", p), Name: fmt.Sprintf("Project %c", 'A'+p)}
		lead := fmt.Sprintf("lead%02d", p)
		agents = append(agents, model.Agent{ID: lead, Project: pr, Parent: "top001"})
		for i := 1; i < size; i++ {
			agents = append(agents, model.Agent{ID: fmt.Sprintf("m%02d%02d", p, i), Project: pr, Parent: lead})
		}
	}
	for _, a := range agents {
		if a.Project != nil {
			project[a.ID] = a.Project.Name
		}
	}
	return agents, project
}

// checkLayout fails t when tiles or frames overlap, a lead isn't above its
// members, or a node sits outside its group.
func checkLayout(t *testing.T, m Map, project map[string]string, hand ...string) {
	t.Helper()
	at := map[string]Node{}
	nodes := m.Nodes[:0:0]
	for _, n := range m.Nodes {
		at[n.ID] = n
		if !slices.Contains(hand, n.ID) {
			nodes = append(nodes, n)
		}
	}
	m.Nodes = nodes
	for _, a := range m.Nodes {
		for _, b := range m.Nodes {
			if a.ID < b.ID && math.Abs(a.X-b.X) < tile && math.Abs(a.Y-b.Y) < tile {
				t.Errorf("%s and %s overlap", a.ID, b.ID)
			}
		}
		if p, ok := at[a.Parent]; ok && project[a.ID] != "" && p.Y >= a.Y {
			t.Errorf("%s (y %g) isn't above %s (y %g)", p.ID, p.Y, a.ID, a.Y)
		}
	}
	for i, g := range m.Groups {
		for _, h := range m.Groups[i+1:] {
			if g.X < h.X+h.W && h.X < g.X+g.W && g.Y < h.Y+h.H && h.Y < g.Y+g.H {
				t.Errorf("groups %s and %s overlap", g.Project, h.Project)
			}
		}
		for _, n := range m.Nodes {
			if project[n.ID] == g.Project && (n.X < g.X || n.X+tile > g.X+g.W || n.Y < g.Y || n.Y+tile > g.Y+g.H) {
				t.Errorf("%s is outside %s", n.ID, g.Project)
			}
		}
	}
}

// fitScale is the zoom that shows every tile on a w by h screen, as the
// map's fit does (80 of margin on each side).
func fitScale(m Map, w, h float64, hand ...string) float64 {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, n := range m.Nodes {
		if slices.Contains(hand, n.ID) {
			continue
		}
		x0, y0, x1, y1 = math.Min(x0, n.X), math.Min(y0, n.Y-40), math.Max(x1, n.X+tile), math.Max(y1, n.Y+tile)
	}
	return math.Min((w-160)/(x1-x0), (h-160)/(y1-y0))
}

func TestArrangeFillsTheScreen(t *testing.T) {
	agents, project := fleet(10, 8)
	v, _ := OpenViews("")
	m := BuildMap(Empty(), agents, "Wall")
	v.Place("Wall", &m, project, t0)
	checkLayout(t, m, project)
	if len(m.Groups) != 10 {
		t.Fatalf("groups: %d", len(m.Groups))
	}
	rows := map[float64]bool{}
	for _, g := range m.Groups {
		rows[g.Y] = true
	}
	if len(rows) < 2 {
		t.Errorf("10 groups in %d row", len(rows))
	}
	// Full tiles (the map shows them from 50%) on a 1080p screen.
	for _, sc := range []struct{ w, h, min float64 }{{1920, 1080, 0.5}, {3840, 2160, 1}} {
		s := fitScale(m, sc.w, sc.h)
		t.Logf("fitted at %gx%g: %.2f", sc.w, sc.h, s)
		if s < sc.min {
			t.Errorf("fitted at %gx%g the map is at %.2f, want %g or more", sc.w, sc.h, s, sc.min)
		}
	}
	if top := m.Nodes[0]; top.Y >= m.Groups[0].Y {
		t.Errorf("the top agent sits in the groups: %+v", top)
	}
}

func TestArrangeKeepsHandSpots(t *testing.T) {
	agents, project := fleet(3, 5)
	v, _ := OpenViews("")
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, project, t0)
	// Dragged: one member far away.
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0102": {5000, 5000}}}, t0.Add(time.Minute))
	// A new project arranges everything that wasn't dragged.
	more, p2 := fleet(4, 5)
	m = BuildMap(Empty(), more, "Desk")
	v.Place("Desk", &m, p2, t0.Add(2*time.Minute))
	checkLayout(t, m, p2, "m0102")
	for _, n := range m.Nodes {
		if n.ID == "m0102" && (n.X != 5000 || n.Y != 5000) {
			t.Errorf("the dragged node moved: %+v", n)
		}
	}
	// Re-arrange: the same, and the dragged node still stays.
	if err := v.Apply("Desk", Move{Arrange: true}, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	l := v.Get("Desk")
	if len(l.Nodes) != 1 || len(l.Groups) != 0 {
		t.Errorf("after arrange the view keeps %d spots and %d frames, want 1 and 0", len(l.Nodes), len(l.Groups))
	}
	m = BuildMap(Empty(), more, "Desk")
	v.Place("Desk", &m, p2, t0.Add(4*time.Minute))
	checkLayout(t, m, p2, "m0102")
}

func TestArrangeAViewFromTheFirstLayout(t *testing.T) {
	agents, project := fleet(10, 8)
	v, _ := OpenViews("")
	// The first layout: every group in one row, nodes on its 240 by 160 cells.
	l := Layout{Zoom: 1, Nodes: map[string]Spot{}, Groups: map[string]Frame{}}
	i := map[string]int{}
	for p := range 10 {
		name := fmt.Sprintf("Project %c", 'A'+p)
		l.Groups[fmt.Sprintf("project %c", 'a'+p)] = Frame{Project: name, X: float64(p) * (oldGroupW + oldGap), W: oldGroupW, H: groupHead + groupPad + 2*oldCellH, At: t0}
	}
	for _, a := range agents {
		if a.Project == nil {
			l.Nodes[a.ID] = Spot{X: 0, Y: -oldCellH - oldGap, At: t0}
			continue
		}
		f := l.Groups["project "+string(a.Project.Name[len(a.Project.Name)-1]+32)]
		k := i[a.Project.Name]
		i[a.Project.Name]++
		l.Nodes[a.ID] = Spot{X: f.X + groupPad + float64(k%4)*oldCellW, Y: groupHead + float64(k/4)*oldCellH, At: t0}
	}
	l.Nodes["m0303"] = Spot{X: 7777, Y: 333, At: t0} // dragged
	v.doc.Views["Desk"] = l
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, project, t0.Add(time.Hour))
	checkLayout(t, m, project, "m0303")
	if s := fitScale(m, 1920, 1080, "m0303"); s < 0.5 {
		t.Errorf("not arranged again: fitted at %.2f", s)
	}
	got := v.Get("Desk")
	if got.Arranged != arrangeVersion || !got.Nodes["m0303"].Hand || got.Nodes["m0303"].X != 7777 {
		t.Errorf("arranged %d, dragged node %+v", got.Arranged, got.Nodes["m0303"])
	}
	// Once arranged, a new agent with room in its group takes a cell and nothing else moves.
	before := map[string]Point{}
	for _, n := range m.Nodes {
		before[n.ID] = Point{n.X, n.Y}
	}
	pr := agents[1].Project
	agents = append(agents, model.Agent{ID: "new001", Project: pr, Parent: "lead00"})
	project["new001"] = pr.Name
	m = BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, project, t0.Add(2*time.Hour))
	checkLayout(t, m, project, "m0303")
	for _, n := range m.Nodes {
		if p, ok := before[n.ID]; ok && p != (Point{n.X, n.Y}) {
			t.Errorf("%s moved", n.ID)
		}
	}
}
