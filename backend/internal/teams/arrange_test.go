package teams

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// fleet is a top agent; teams, each a lead with its reports, in a project
// of the team's own ("Team A"...); singles under the top agent with no
// project; and loose agents not in the team file (so under the top agent), a
// third of them with no project and the rest in "Side 1" to "Side 3". Roles
// are as Place gives them.
type fleet struct {
	agents  []model.Agent
	project map[string]string
}

func org(sizes []int, singles, loose int) fleet {
	f := fleet{agents: []model.Agent{{ID: "top001", Role: RoleLead}}, project: map[string]string{}}
	for p, n := range sizes {
		lead, team := fmt.Sprintf("lead%02d", p), fmt.Sprintf("Team %c", 'A'+p)
		f.agents = append(f.agents, model.Agent{ID: lead, Parent: "top001", Role: RoleLead})
		f.project[lead] = team
		for i := range n {
			id := fmt.Sprintf("m%02d%02d", p, i)
			f.agents = append(f.agents, model.Agent{ID: id, Parent: lead, Role: RoleMember})
			f.project[id] = team
		}
	}
	for i := range singles {
		f.agents = append(f.agents, model.Agent{ID: fmt.Sprintf("one%03d", i), Parent: "top001", Role: RoleMember})
	}
	for i := range loose {
		id := fmt.Sprintf("loose%d", i)
		f.agents = append(f.agents, model.Agent{ID: id, Parent: "top001", Role: RoleMember})
		if i%3 != 0 {
			f.project[id] = fmt.Sprintf("Side %d", 1+i%3)
		}
	}
	return f
}

func (f fleet) place(v *Views, at time.Time) (map[string]Node, Map) {
	m := BuildMap(Empty(), f.agents, "Desk")
	v.Place("Desk", &m, f.project, at)
	out := map[string]Node{}
	for _, n := range m.Nodes {
		out[n.ID] = n
	}
	return out, m
}

// checkBunches fails t when tiles overlap, the top agent isn't above
// everyone, a lead isn't above its project's other agents, or two
// projects' bunches overlap.
func checkBunches(t *testing.T, f fleet, at map[string]Node, hand ...string) {
	t.Helper()
	skip := map[string]bool{}
	for _, h := range hand {
		skip[h] = true
	}
	box := map[string][4]float64{}
	for id, a := range at {
		if skip[id] {
			continue
		}
		for other, b := range at {
			if !skip[other] && id < other && math.Abs(a.X-b.X) < tile && math.Abs(a.Y-b.Y) < tile {
				t.Errorf("%s and %s overlap", id, other)
			}
		}
		if id != "top001" && a.Y <= at["top001"].Y {
			t.Errorf("%s isn't below the top agent", id)
		}
		p := f.project[id]
		bx, ok := box[p]
		if !ok {
			bx = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		}
		box[p] = [4]float64{math.Min(bx[0], a.X), math.Min(bx[1], a.Y), math.Max(bx[2], a.X+tile), math.Max(bx[3], a.Y+tile)}
		if p != "" && a.Role == RoleMember {
			if lead, ok := at[a.Parent]; ok && !skip[a.Parent] && f.project[a.Parent] == p && lead.Y >= a.Y {
				t.Errorf("%s isn't below its lead", id)
			}
		}
	}
	for p, a := range box {
		for q, b := range box {
			if p < q && p != "" && q != "" && a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3] {
				t.Errorf("bunches %q and %q overlap", p, q)
			}
		}
	}
}

func fitScale(at map[string]Node, w, h float64) float64 {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, n := range at {
		x0, y0, x1, y1 = math.Min(x0, n.X), math.Min(y0, n.Y-40), math.Max(x1, n.X+tile), math.Max(y1, n.Y+tile)
	}
	return math.Min((w-160)/(x1-x0), (h-160)/(y1-y0))
}

func TestArrangeBunches(t *testing.T) {
	f := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	at, m := f.place(v, t0)
	checkBunches(t, f, at)
	// Each team's lead sits on top of its bunch, over its members.
	for _, lead := range []string{"lead00", "lead01", "lead02"} {
		for id, n := range at {
			if f.project[id] == f.project[lead] && id != lead && n.Y <= at[lead].Y {
				t.Errorf("%s isn't below %s", id, lead)
			}
		}
	}
	// Every agent is placed (no hidden side area), and 60 agents fit as tiles on a 1080p screen.
	if len(at) != len(f.agents) {
		t.Errorf("%d of %d agents placed", len(at), len(f.agents))
	}
	if s := fitScale(at, 1920, 1080); s < 0.5 {
		t.Errorf("fitted at 1920x1080: %.2f", s)
	}
	if m.View.Zoom != 1 {
		t.Errorf("view zoom %g", m.View.Zoom)
	}
}

func TestArrangeKeepsHandSpots(t *testing.T) {
	v, _ := OpenViews("")
	f := org([]int{3, 3}, 1, 2)
	f.place(v, t0)
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0101": {5000, 5000}}}, t0.Add(time.Minute))
	f.agents = append(f.agents, model.Agent{ID: "m0103", Parent: "lead01", Role: RoleMember})
	f.project["m0103"] = "Team B"
	at, _ := f.place(v, t0.Add(2*time.Minute))
	checkBunches(t, f, at, "m0101")
	if n := at["m0101"]; n.X != 5000 || n.Y != 5000 {
		t.Errorf("the dragged node moved: %+v", n)
	}
	if err := v.Apply("Desk", Move{Arrange: true}, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l := v.Get("Desk"); len(l.Nodes) != 1 {
		t.Errorf("after arrange the view keeps %d spots, want 1", len(l.Nodes))
	}
	at, _ = f.place(v, t0.Add(4*time.Minute))
	checkBunches(t, f, at, "m0101")
}

func TestArrangeMigrates(t *testing.T) {
	f := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	// The first layout: everyone in rows of 8, one tile dragged, a saved view.
	l := Layout{Zoom: 0.6, Center: Point{X: 640, Y: 340}, Nodes: map[string]Spot{}, Groups: map[string]Frame{}}
	for i, a := range f.agents {
		l.Nodes[a.ID] = Spot{X: float64(i%8) * 240, Y: -float64(i/8+1)*160 - 80, At: t0}
	}
	l.Nodes["m0103"] = Spot{X: 7777, Y: 333, At: t0}
	v.doc.Views["Desk"] = l
	at, m := f.place(v, t0.Add(time.Hour))
	checkBunches(t, f, at)
	if got := v.Get("Desk"); got.Arranged != arrangeVersion || got.Nodes["m0103"].Hand || m.View.Zoom != 1 || m.View.Center != (Point{}) {
		t.Errorf("from the first layout: arranged %d, m0103 %+v, view %g at %v", got.Arranged, got.Nodes["m0103"], m.View.Zoom, m.View.Center)
	}
	// Arrangement 3: a drag from before its tree goes; a later one stays.
	l3 := v.Get("Desk")
	l3.Arranged, l3.Zoom = 3, 0.5
	l3.Nodes["m0102"] = Spot{X: 1444, Y: -233, At: t0, Hand: true}
	l3.Nodes["m0001"] = Spot{X: 9000, Y: 9000, At: t0.Add(5 * time.Hour), Hand: true}
	v.doc.Views["Desk"] = l3
	at, m = f.place(v, t0.Add(6*time.Hour))
	checkBunches(t, f, at, "m0001")
	if n := at["m0001"]; n.X != 9000 || at["m0102"].Y == -233 || m.View.Zoom != 1 {
		t.Errorf("from arrangement 3: m0001 %+v, m0102 %+v, zoom %g", n, at["m0102"], m.View.Zoom)
	}
	// Arrangements 4 and 5: the drags stay, the view goes.
	for _, from := range []int{4, 5} {
		lx := v.Get("Desk")
		lx.Arranged, lx.Zoom, lx.Center = from, 0.183, Point{X: 5, Y: 5}
		v.doc.Views["Desk"] = lx
		at, m = f.place(v, t0.Add(time.Duration(7+from)*time.Hour))
		if at["m0001"].X != 9000 || m.View.Zoom != 1 || m.View.Center != (Point{}) {
			t.Errorf("from arrangement %d: m0001 %+v, view %g at %v", from, at["m0001"], m.View.Zoom, m.View.Center)
		}
	}
}
