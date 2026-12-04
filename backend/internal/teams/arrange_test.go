package teams

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// org is a top agent with leads of reports each (sizes[i] reports), singles
// under the top agent, and loose agents not in the team file. Roles are as
// Place gives them.
func org(sizes []int, singles, loose int) []model.Agent {
	agents := []model.Agent{{ID: "top001", Role: RoleLead}}
	for p, n := range sizes {
		lead := fmt.Sprintf("lead%02d", p)
		agents = append(agents, model.Agent{ID: lead, Parent: "top001", Role: RoleLead})
		for i := range n {
			agents = append(agents, model.Agent{ID: fmt.Sprintf("m%02d%02d", p, i), Parent: lead, Role: RoleMember})
		}
	}
	for i := range singles {
		agents = append(agents, model.Agent{ID: fmt.Sprintf("one%03d", i), Parent: "top001", Role: RoleMember})
	}
	for i := range loose {
		agents = append(agents, model.Agent{ID: fmt.Sprintf("loose%d", i), Role: RoleSolo})
	}
	return agents
}

func place(t *testing.T, v *Views, agents []model.Agent, at time.Time) map[string]Node {
	t.Helper()
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, map[string]string{}, at)
	out := map[string]Node{}
	for _, n := range m.Nodes {
		out[n.ID] = n
	}
	return out
}

// checkTree fails t when tiles overlap, a parent isn't above and over its
// reports, or an unassigned agent sits in the tree.
func checkTree(t *testing.T, at map[string]Node, hand ...string) {
	t.Helper()
	skip := map[string]bool{}
	for _, h := range hand {
		skip[h] = true
	}
	treeRight := math.Inf(-1)
	for _, a := range at {
		if a.Role != RoleSolo && !skip[a.ID] {
			treeRight = math.Max(treeRight, a.X+tile)
		}
	}
	kids := map[string][]Node{}
	for _, a := range at {
		if skip[a.ID] {
			continue
		}
		for _, b := range at {
			if !skip[b.ID] && a.ID < b.ID && math.Abs(a.X-b.X) < tile && math.Abs(a.Y-b.Y) < tile {
				t.Errorf("%s and %s overlap", a.ID, b.ID)
			}
		}
		if a.Role == RoleSolo && a.X < treeRight {
			t.Errorf("unassigned %s sits in the tree (x %g, tree to %g)", a.ID, a.X, treeRight)
		}
		if p, ok := at[a.Parent]; ok && !skip[a.Parent] {
			if p.Y >= a.Y {
				t.Errorf("%s isn't above %s", p.ID, a.ID)
			}
			kids[p.ID] = append(kids[p.ID], a)
		}
	}
	for id, ks := range kids { // a parent is centred over its reports
		x0, x1 := math.Inf(1), math.Inf(-1)
		for _, k := range ks {
			x0, x1 = math.Min(x0, k.X), math.Max(x1, k.X)
		}
		if c := at[id].X; math.Abs(c-(x0+x1)/2) > CellW/2+1 {
			t.Errorf("%s (x %g) isn't over its reports (%g to %g)", id, c, x0, x1)
		}
	}
}

func TestArrangeTree(t *testing.T) {
	v, _ := OpenViews("")
	at := place(t, v, org([]int{6, 5, 5}, 3, 40), t0)
	checkTree(t, at)
	// Boss on top; leads and singles in the row below; reports below their lead.
	if at["top001"].Y != 0 || at["lead00"].Y != CellH || at["one000"].Y != CellH || at["m0000"].Y != 2*CellH {
		t.Errorf("rows: top %g, lead %g, single %g, report %g", at["top001"].Y, at["lead00"].Y, at["one000"].Y, at["m0000"].Y)
	}
	// Subtrees side by side, never overlapping: lead01's reports start right of lead00's.
	if at["m0100"].X <= at["m0005"].X {
		t.Errorf("subtrees overlap: %g, %g", at["m0005"].X, at["m0100"].X)
	}
	// A lead with many reports wraps them in rows.
	v2, _ := OpenViews("")
	at = place(t, v2, org([]int{15}, 0, 0), t0)
	checkTree(t, at)
	if at["m0014"].Y != 4*CellH {
		t.Errorf("15 reports: last at row %g", at["m0014"].Y/CellH)
	}
}

func TestArrangeKeepsHandSpots(t *testing.T) {
	v, _ := OpenViews("")
	agents := org([]int{3, 3}, 1, 2)
	place(t, v, agents, t0)
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0101": {5000, 5000}}}, t0.Add(time.Minute))
	// A new agent arranges everything that wasn't dragged.
	agents = append(agents, model.Agent{ID: "m0103", Parent: "lead01", Role: RoleMember})
	at := place(t, v, agents, t0.Add(2*time.Minute))
	checkTree(t, at, "m0101")
	if n := at["m0101"]; n.X != 5000 || n.Y != 5000 {
		t.Errorf("the dragged node moved: %+v", n)
	}
	if err := v.Apply("Desk", Move{Arrange: true}, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l := v.Get("Desk"); len(l.Nodes) != 1 {
		t.Errorf("after arrange the view keeps %d spots, want 1", len(l.Nodes))
	}
	at = place(t, v, agents, t0.Add(4*time.Minute))
	checkTree(t, at, "m0101")
}

func TestArrangeAViewFromTheFirstLayout(t *testing.T) {
	agents := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	// The first layout with no projects: everyone in rows of 8, one tile dragged, a saved view.
	l := Layout{Zoom: 0.6, Center: Point{X: 640, Y: 340}, Nodes: map[string]Spot{}, Groups: map[string]Frame{}}
	for i, a := range agents {
		l.Nodes[a.ID] = Spot{X: float64(i%8) * 240, Y: -float64(i/8+1)*160 - 80, At: t0}
	}
	l.Nodes["m0103"] = Spot{X: 7777, Y: 333, At: t0} // dragged in the old grid
	v.doc.Views["Desk"] = l
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, map[string]string{}, t0.Add(time.Hour))
	at := map[string]Node{}
	for _, n := range m.Nodes {
		at[n.ID] = n
	}
	checkTree(t, at) // the old drag means nothing in the tree: it is arranged too
	got := v.Get("Desk")
	if got.Arranged != arrangeVersion || got.Nodes["m0103"].Hand || m.View.Zoom != 1 || m.View.Center != (Point{}) {
		t.Errorf("arranged %d, m0103 %+v, view %g at %v: want everything arranged and the view fitted", got.Arranged, got.Nodes["m0103"], m.View.Zoom, m.View.Center)
	}
}

func TestArrangeDropsDragsFromBeforeTheTree(t *testing.T) {
	agents := org([]int{3, 3}, 1, 0)
	v, _ := OpenViews("")
	// Arrangement 3: the tree at t0+1h, an old-grid drag kept from t0, a real drag at t0+2h.
	l := Layout{Zoom: 1.3, Center: Point{X: 600, Y: 300}, Arranged: 3, Nodes: map[string]Spot{}, Groups: map[string]Frame{}}
	for i, a := range agents {
		l.Nodes[a.ID] = Spot{X: float64(i) * CellW, Y: 0, At: t0.Add(time.Hour)}
	}
	l.Nodes["m0102"] = Spot{X: 1444, Y: -233, At: t0, Hand: true}
	l.Nodes["m0001"] = Spot{X: 9000, Y: 9000, At: t0.Add(2 * time.Hour), Hand: true}
	v.doc.Views["Desk"] = l
	m := BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, map[string]string{}, t0.Add(3*time.Hour))
	at := map[string]Node{}
	for _, n := range m.Nodes {
		at[n.ID] = n
	}
	checkTree(t, at, "m0001")
	if at["m0102"].Y <= at["lead01"].Y {
		t.Errorf("m0102 (y %g) isn't below its lead (y %g)", at["m0102"].Y, at["lead01"].Y)
	}
	if n := at["m0001"]; n.X != 9000 || n.Y != 9000 {
		t.Errorf("a drag made on the tree moved: %+v", n)
	}
	if m.View.Zoom != 1 || m.View.Center != (Point{}) {
		t.Errorf("view %g at %v: want it fitted again", m.View.Zoom, m.View.Center)
	}
	// Arrangement 4: only the saved view goes; spots, dragged ones too, stay.
	l4 := v.Get("Desk")
	l4.Arranged, l4.Zoom, l4.Center = 4, 0.183, Point{X: 5, Y: 5}
	l4.Nodes["m0102"] = Spot{X: 4321, Y: 1234, At: t0.Add(4 * time.Hour), Hand: true}
	v.doc.Views["Desk"] = l4
	m = BuildMap(Empty(), agents, "Desk")
	v.Place("Desk", &m, map[string]string{}, t0.Add(5*time.Hour))
	if got := v.Get("Desk"); got.Zoom != 1 || got.Center != (Point{}) || got.Nodes["m0102"].X != 4321 || got.Nodes["lead00"].X != l4.Nodes["lead00"].X {
		t.Errorf("from arrangement 4: view %g at %v, m0102 %+v", got.Zoom, got.Center, got.Nodes["m0102"])
	}
}
