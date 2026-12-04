package teams

import (
	"fmt"
	"math"
	"slices"
	"strings"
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
	named   map[string]bool // parents the team file names (the rest are by default)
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
	return f.placeAs(v, at, false)
}

// placeLive places f as a read while the map is open (PlaceLive).
func (f fleet) placeLive(v *Views, at time.Time) (map[string]Node, Map) {
	return f.placeAs(v, at, true)
}

func (f fleet) placeAs(v *Views, at time.Time, live bool) (map[string]Node, Map) {
	m := BuildMap(Empty(), f.agents, "Desk")
	for i := range m.Nodes {
		if f.named[m.Nodes[i].ID] || m.Nodes[i].Role == RoleLead || f.project[m.Nodes[i].Parent] != "" {
			m.Nodes[i].DefaultParent = false
		}
	}
	if live {
		v.PlaceLive("Desk", &m, f.project, at)
	} else {
		v.Place("Desk", &m, f.project, at)
	}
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
	l3.Nodes["one000"] = Spot{X: 9000, Y: 9000, At: t0.Add(5 * time.Hour), Hand: true}
	v.doc.Views["Desk"] = l3
	at, m = f.place(v, t0.Add(6*time.Hour))
	checkBunches(t, f, at, "one000")
	if n := at["one000"]; n.X != 9000 || at["m0102"].Y == -233 || m.View.Zoom != 1 {
		t.Errorf("from arrangement 3: one000 %+v, m0102 %+v, zoom %g", n, at["m0102"], m.View.Zoom)
	}
	// Arrangements 4 and 5: the drags stay, the view goes.
	for _, from := range []int{4, 5} {
		lx := v.Get("Desk")
		lx.Arranged, lx.Zoom, lx.Center = from, 0.183, Point{X: 5, Y: 5}
		v.doc.Views["Desk"] = lx
		at, m = f.place(v, t0.Add(time.Duration(7+from)*time.Hour))
		if at["one000"].X != 9000 || m.View.Zoom != 1 || m.View.Center != (Point{}) {
			t.Errorf("from arrangement %d: one000 %+v, view %g at %v", from, at["one000"], m.View.Zoom, m.View.Center)
		}
	}
	// Arrangement 9: a drag inside a team block was made against the old
	// block and goes; one outside the teams stays.
	l9 := v.Get("Desk")
	l9.Arranged = 9
	l9.Nodes["m0202"] = Spot{X: 8000, Y: 8000, At: t0.Add(20 * time.Hour), Hand: true}
	v.doc.Views["Desk"] = l9
	at, _ = f.place(v, t0.Add(21*time.Hour))
	if s := v.Get("Desk").Nodes["m0202"]; s.Hand || at["one000"].X != 9000 {
		t.Errorf("from arrangement 9: m0202 %+v, one000 %+v", s, at["one000"])
	}
}

// checkTree fails t when a parent's children aren't contiguous (a tile of
// another parent between its leftmost and rightmost child in one row) or
// when two straight parent-child lines of different parents cross.
func checkTree(t *testing.T, at map[string]Node) {
	t.Helper()
	for _, p := range treeProblems(at) {
		t.Error(p)
	}
}

func treeProblems(at map[string]Node) []string {
	var out []string
	type span struct{ x0, x1 float64 }
	runs := map[string]map[float64]span{} // parent -> row top -> its children's extent
	for _, n := range at {
		if _, ok := at[n.Parent]; !ok {
			continue
		}
		if runs[n.Parent] == nil {
			runs[n.Parent] = map[float64]span{}
		}
		s, ok := runs[n.Parent][n.Y]
		if !ok {
			s = span{n.X, n.X}
		}
		runs[n.Parent][n.Y] = span{math.Min(s.x0, n.X), math.Max(s.x1, n.X)}
	}
	for p, rows := range runs {
		for y, s := range rows {
			for id, n := range at {
				if n.Y == y && n.Parent != p && n.X > s.x0 && n.X < s.x1 {
					out = append(out, fmt.Sprintf("%s (under %s) sits among %s's children", id, n.Parent, p))
				}
			}
		}
	}
	// The lines, from a parent's bottom centre to a child's top centre. The
	// top agent's (top001) are drawn as the map draws them, out across the
	// channel right under it and then down (MAP-01): one of those may cross
	// no other parent's line, nor pass over another parent's tile.
	type line struct {
		parent, child  string
		ax, ay, bx, by float64
	}
	var lines []line
	for id, n := range at {
		p, ok := at[n.Parent]
		if !ok {
			continue
		}
		px, cx := p.X+tile/2, n.X+tile/2
		if n.Parent != "top001" {
			lines = append(lines, line{n.Parent, id, px, p.Y + tile, cx, n.Y})
			continue
		}
		run := p.Y + tile + 10
		lines = append(lines, line{n.Parent, id, px, run, cx, run}, line{n.Parent, id, cx, run, cx, n.Y})
		for other, o := range at {
			if o.Parent != "top001" && other != "top001" && cx > o.X && cx < o.X+tile && n.Y > o.Y && run < o.Y+tile {
				out = append(out, fmt.Sprintf("top001->%s passes over %s", id, other))
			}
		}
	}
	side := func(ax, ay, bx, by, cx, cy float64) float64 { return (bx-ax)*(cy-ay) - (by-ay)*(cx-ax) }
	for i, a := range lines {
		for _, b := range lines[i+1:] {
			if a.parent == b.parent {
				continue
			}
			d1, d2 := side(a.ax, a.ay, a.bx, a.by, b.ax, b.ay), side(a.ax, a.ay, a.bx, a.by, b.bx, b.by)
			d3, d4 := side(b.ax, b.ay, b.bx, b.by, a.ax, a.ay), side(b.ax, b.ay, b.bx, b.by, a.bx, a.by)
			if d1*d2 < 0 && d3*d4 < 0 {
				out = append(out, fmt.Sprintf("%s->%s crosses %s->%s", a.parent, a.child, b.parent, b.child))
			}
		}
	}
	return out
}

func TestTreeProblems(t *testing.T) {
	// Two leads side by side, one's report between the other's two: both
	// the run and the lines are broken.
	at := map[string]Node{
		"aaa001": {ID: "aaa001", X: 0, Y: 0}, "bbb001": {ID: "bbb001", X: 300, Y: 0},
		"aaa002": {ID: "aaa002", X: 0, Y: 190, Parent: "aaa001"}, "aaa003": {ID: "aaa003", X: 300, Y: 190, Parent: "aaa001"},
		"bbb002": {ID: "bbb002", X: 150, Y: 190, Parent: "bbb001"},
	}
	got := strings.Join(treeProblems(at), "; ")
	if !strings.Contains(got, "bbb002 (under bbb001) sits among aaa001's children") || !strings.Contains(got, "crosses") {
		t.Errorf("problems: %s", got)
	}
}

// columns is how many columns ids take: the most in one row.
func columns(at map[string]Node, ids []string) int {
	rows := map[float64]int{}
	most := 0
	for _, id := range ids {
		rows[at[id].Y]++
		most = max(most, rows[at[id].Y])
	}
	return most
}

func TestArrangeTree(t *testing.T) {
	big := org([]int{6, 5, 5}, 3, 40)
	// Sub-leads: m0000 with three reports, m0100 with two (one with no
	// project), and an agent of Team C that reports to the top agent.
	sub := org([]int{6, 5, 5}, 3, 40)
	for i := range 3 {
		id := fmt.Sprintf("s00%02d", i)
		sub.agents = append(sub.agents, model.Agent{ID: id, Parent: "m0000", Role: RoleMember})
		sub.project[id] = "Team A"
	}
	sub.agents = append(sub.agents, model.Agent{ID: "s0100", Parent: "m0100", Role: RoleMember}, model.Agent{ID: "s0101", Parent: "m0100", Role: RoleMember},
		model.Agent{ID: "x0200", Parent: "top001", Role: RoleMember})
	sub.project["s0100"], sub.project["x0200"] = "Team B", "Team C"
	for i := range sub.agents {
		if id := sub.agents[i].ID; id == "m0000" || id == "m0100" {
			sub.agents[i].Role = RoleLead
		}
	}
	for name, f := range map[string]fleet{"teams and loose agents": big, "sub-leads": sub, "a wide fleet": org([]int{5, 6, 7}, 50, 0), "one team": org([]int{4}, 20, 0),
		"many teams": org([]int{3, 4, 5, 3, 4}, 10, 5), "no loose agents": org([]int{6, 5}, 0, 0)} {
		t.Run(name, func(t *testing.T) {
			v, _ := OpenViews("")
			at, _ := f.place(v, t0)
			if len(at) != len(f.agents) {
				t.Errorf("%d of %d agents placed", len(at), len(f.agents))
			}
			checkBunches(t, f, at)
			checkTree(t, at)
			// The top agent is centred over the whole map.
			x0, x1 := math.Inf(1), math.Inf(-1)
			for _, n := range at {
				x0, x1 = math.Min(x0, n.X), math.Max(x1, n.X+tile)
			}
			if c := at["top001"].X + tile/2; math.Abs(c-(x0+x1)/2) > 1 {
				t.Errorf("the top agent's centre is at %g, the map's at %g", c, (x0+x1)/2)
			}
			// Each lead is centred over its reports.
			for id := range at {
				var kids []string
				lo, hi := math.Inf(1), math.Inf(-1)
				for kid, n := range at {
					if n.Parent == id && f.project[kid] != "" && f.project[kid] == f.project[id] || n.Parent == id && f.project[kid] == "" && f.project[id] != "" {
						kids = append(kids, kid)
						lo, hi = math.Min(lo, n.X), math.Max(hi, n.X)
					}
				}
				if len(kids) > 0 && math.Abs(at[id].X-(lo+hi)/2) > CellW/2+1 {
					t.Errorf("%s at %g isn't over its reports (%g to %g)", id, at[id].X, lo, hi)
				}
			}
		})
	}
	// A sub-lead's reports sit below it, in one run.
	v, _ := OpenViews("")
	at, _ := sub.place(v, t0)
	for _, id := range []string{"s0000", "s0001", "s0002"} {
		if at[id].Y <= at["m0000"].Y {
			t.Errorf("%s isn't below its sub-lead", id)
		}
	}
	// An agent of Team C under the top agent sits to the right of the team's
	// block, level with its first row of reports (MAP-14).
	if x, first := at["x0200"], at["m0200"]; x.Y != first.Y || x.X <= at["m0202"].X {
		t.Errorf("x0200, under the top agent, isn't right of its team's first row: %+v, first row at %+v", x, first)
	}
}

func TestArrangeSquare(t *testing.T) {
	f := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	var team, loose []string
	for _, a := range f.agents {
		switch {
		case a.Parent == "lead00":
			team = append(team, a.ID)
		case a.Parent == "top001" && f.project[a.ID] == "":
			loose = append(loose, a.ID)
		}
	}
	if c := columns(at, team); c > 3 {
		t.Errorf("6 reports take %d columns", c)
	}
	if c := columns(at, loose); c > square(len(loose), 2) {
		t.Errorf("%d agents with no project take %d columns", len(loose), c)
	}
}

func TestArrangeFit(t *testing.T) {
	// Three teams and 50 agents with no project: the bunches of arrangement 7
	// fitted 0.477 at 1920x1080. On a desk screen with the sidebar, below 0.40
	// tiles turn into chips.
	f := org([]int{5, 6, 7}, 50, 0)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	if s := fitScale(at, 1920, 1080); s < 0.477 {
		t.Errorf("fitted at 1920x1080: %.3f", s)
	}
	if s := fitScale(at, 1712, 1036); s < 0.40 {
		t.Errorf("fitted on a desk screen: %.3f", s)
	}
}

func TestArrangeCompact(t *testing.T) {
	// MAP-14 (build10.py compact2()): two columns of reports, one each side
	// of a centre channel, the lead centred on it; rows fill inner left, then
	// inner right, 84 apart. The offsets from the lead are compact2's own,
	// for the board's workshop (6 reports, 3 rows: a trunk of 4, so a channel
	// of 4 x 9 + 2 x 20 = 76) and reels (2 reports, one row: 70) teams.
	f := org([]int{6, 2, 9}, 3, 20)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	want := map[string][][2]float64{
		"lead00": {{-98, 204}, {98, 204}, {-98, 408}, {98, 408}, {-98, 612}, {98, 612}},
		"lead01": {{-95, 204}, {95, 204}},
	}
	for lead, offs := range want {
		p := lead[4:]
		for i, o := range offs {
			id := fmt.Sprintf("m%s%02d", p, i)
			if d := [2]float64{at[id].X - at[lead].X, at[id].Y - at[lead].Y}; d != o {
				t.Errorf("%s is at %v from %s, want %v", id, d, lead, o)
			}
		}
	}
	// Nine reports take the wide block: four columns, 46 apart beside the
	// channel, which a trunk of 5 makes 5 x 9 + 2 x 20 = 85 wide.
	xs := map[float64]bool{}
	for i := range 9 {
		xs[at[fmt.Sprintf("m02%02d", i)].X-at["lead02"].X] = true
	}
	in := 85/2.0 + tile/2 // a tile beside the channel, from the lead's left
	// The ninth, alone in the last row, sits centred under the lead.
	if len(xs) != 5 || !xs[-in] || !xs[-in-166] || !xs[in] || !xs[in+166] || !xs[0] {
		t.Errorf("nine reports at %v from their lead", xs)
	}
}

// TestArrangeLoneLastReport: a team of five (as the Warden and Cyberbrain
// blocks) has two rows of two and its fifth report centred under the lead,
// where the trunk ends.
func TestArrangeLoneLastReport(t *testing.T) {
	f := org([]int{5, 1}, 2, 4)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	last, lead := at["m0004"], at["lead00"]
	if last.X != lead.X {
		t.Errorf("the lone last report is at x %g, its lead at %g", last.X, lead.X)
	}
	for i := range 4 {
		if n := at[fmt.Sprintf("m00%02d", i)]; n.Y >= last.Y || n.X == lead.X {
			t.Errorf("m00%02d at (%g, %g): want two columns above the lone report at %g", i, n.X, n.Y, last.Y)
		}
	}
	// A single report sits straight under its lead.
	if one := at["m0100"]; one.X != at["lead01"].X {
		t.Errorf("a single report at x %g, its lead at %g", one.X, at["lead01"].X)
	}
}

func TestArrangeNamedReports(t *testing.T) {
	// Four agents report to the top agent by name, with no team: three with
	// no project and one in a project with no lead. They go in the middle's
	// first row, right under the top agent; no default report sits above
	// one of them in its column.
	f := org([]int{6, 5, 5}, 0, 50)
	f.named = map[string]bool{}
	for i := range 3 {
		id := fmt.Sprintf("own%03d", i)
		f.agents = append(f.agents, model.Agent{ID: id, Parent: "top001", Role: RoleMember})
		f.named[id] = true
	}
	f.agents = append(f.agents, model.Agent{ID: "own100", Parent: "top001", Role: RoleMember})
	f.named["own100"], f.project["own100"] = true, "Side 2"
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	checkBunches(t, f, at)
	checkTree(t, at)
	band := at["lead00"].Y
	for id := range f.named {
		n := at[id]
		if n.Y != band {
			t.Errorf("%s isn't in the band's first row: %+v (first row at %g)", id, n, band)
		}
		for other, o := range at {
			if !f.named[other] && o.Parent == "top001" && o.Role == RoleMember && o.Y < n.Y && math.Abs(o.X-n.X) < tile {
				t.Errorf("%s, a default report, sits above %s", other, id)
			}
		}
	}
	if s := fitScale(at, 1712, 1036); s < 0.40 {
		t.Errorf("fitted on a desk screen: %.3f", s)
	}
}

// TestArrangeNewTeam: the team file gives agents a new lead. Their old spots,
// even ones moved by hand, give way, and every child sits below its parent.
func TestArrangeNewTeam(t *testing.T) {
	v, _ := OpenViews("")
	f := org([]int{3, 2}, 4, 3)
	f.place(v, t0)
	// The four singles were dragged by hand, off to the right: the reports
	// higher up, the coming lead lower down.
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{
		"one000": {4000, 3000}, "one001": {4000, 1500}, "one002": {4200, 1500}, "one003": {4400, 1500},
	}}, t0.Add(time.Minute))
	kept, _ := f.place(v, t0.Add(2*time.Minute))
	if n := kept["one001"]; n.Y != 1500 {
		t.Fatalf("a hand spot moved with no change to the tree: %+v", n)
	}
	// The team file now makes one000 a lead, with the other three reporting to it.
	for i := range f.agents {
		switch f.agents[i].ID {
		case "one000":
			f.agents[i].Role = RoleLead
		case "one001", "one002", "one003":
			f.agents[i].Parent = "one000"
		}
	}
	f.named = map[string]bool{"one000": true}
	at, _ := f.place(v, t0.Add(3*time.Minute))
	for id, n := range at {
		if p, ok := at[n.Parent]; ok && n.Y <= p.Y {
			t.Errorf("%s (y %v) is not below its parent %s (y %v)", id, n.Y, p.ID, p.Y)
		}
	}
	if s := v.Get("Desk").Nodes["one001"]; s.Hand || s.Parent != "one000" {
		t.Errorf("one001's spot after the change: %+v, want arranged, under one000", s)
	}
	// And a change back is a change too.
	for i := range f.agents {
		if f.agents[i].Parent == "one000" {
			f.agents[i].Parent = "lead01"
		}
	}
	at, _ = f.place(v, t0.Add(4*time.Minute))
	for id, n := range at {
		if p, ok := at[n.Parent]; ok && n.Y <= p.Y {
			t.Errorf("after moving back, %s (y %v) is not below its parent %s (y %v)", id, n.Y, p.ID, p.Y)
		}
	}
}

// TestArrangeLeadOutsideItsProject: a team's lead runs outside the project's
// folders, so it has no project. It still heads its team: above its reports,
// right over them, not in the row of the top agent's own reports.
func TestArrangeLeadOutsideItsProject(t *testing.T) {
	v, _ := OpenViews("")
	f := org([]int{3, 4}, 2, 3)
	delete(f.project, "lead01") // Team B's lead has no project
	f.named = map[string]bool{"lead01": true}
	at, _ := f.place(v, t0)
	lead := at["lead01"]
	x0, x1 := math.Inf(1), math.Inf(-1)
	for id, n := range at {
		if n.Parent == "lead01" {
			if n.Y <= lead.Y {
				t.Errorf("%s (y %v) is not below its lead (y %v)", id, n.Y, lead.Y)
			}
			x0, x1 = math.Min(x0, n.X), math.Max(x1, n.X)
		}
	}
	if mid := lead.X + tile/2; mid < x0 || mid > x1+tile {
		t.Errorf("lead01's middle %v is not over its reports (x %v to %v)", mid, x0, x1+tile)
	}
	for id, n := range at {
		if strings.HasPrefix(id, "m01") && n.Y > lead.Y+3*CellH {
			t.Errorf("%s sits far from its lead: y %v, lead y %v", id, n.Y, lead.Y)
		}
	}
}

func TestArrangeSevenTeams(t *testing.T) {
	// Seven teams and a big set with no project, three of them named as the
	// top agent's reports: too wide for one row of teams, so they take two
	// tiers. The map still fits a 16:9 screen at 0.40 or more (full tiles,
	// not chips), and every child sits below its parent.
	f := org([]int{6, 5, 5, 4, 2, 3, 2}, 0, 0)
	f.named = map[string]bool{}
	for i := range 40 {
		id := fmt.Sprintf("one%03d", i)
		f.agents = append(f.agents, model.Agent{ID: id, Parent: "top001", Role: RoleMember})
		f.named[id] = i < 3
	}
	for i := range 8 {
		id := fmt.Sprintf("side%02d", i)
		f.agents = append(f.agents, model.Agent{ID: id, Parent: "top001", Role: RoleMember})
		f.project[id] = "Side 1"
	}
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	checkBunches(t, f, at)
	checkTree(t, at)
	for id, n := range at {
		if p, ok := at[n.Parent]; ok && n.Y <= p.Y {
			t.Errorf("%s isn't below its parent %s", id, n.Parent)
		}
	}
	tiers := map[float64]bool{}
	for _, a := range f.agents {
		if a.Role == RoleLead && a.Parent == "top001" {
			tiers[at[a.ID].Y] = true
		}
	}
	if len(tiers) < 2 {
		t.Errorf("the seven teams' leads sit in %d tier(s)", len(tiers))
	}
	if s := fitScale(at, 1920, 1080); s < 0.40 {
		t.Errorf("fitted at 1920x1080: %.3f", s)
	}
	if s := fitScale(at, 1712, 1036); s < 0.40 {
		t.Errorf("fitted on a desk screen: %.3f", s)
	}
	t.Logf("fit %.3f at 1920x1080, %.3f on a desk", fitScale(at, 1920, 1080), fitScale(at, 1712, 1036))
}

// relink gives id a new parent, and the parent a lead's role (as Place would).
func (f *fleet) relink(id, parent string) {
	for i := range f.agents {
		switch f.agents[i].ID {
		case id:
			f.agents[i].Parent = parent
		case parent:
			f.agents[i].Role = RoleLead
		}
	}
}

// checkCalm fails t when a node of before other than those in moved has a
// different spot in after, or when a moved node isn't below its parent or
// overlaps another tile.
func checkCalm(t *testing.T, before, after map[string]Node, moved ...string) {
	t.Helper()
	for id, b := range before {
		if a := after[id]; !slices.Contains(moved, id) && (a.X != b.X || a.Y != b.Y) {
			t.Errorf("%s moved from (%g, %g) to (%g, %g)", id, b.X, b.Y, a.X, a.Y)
		}
	}
	for _, id := range moved {
		n := after[id]
		if p, ok := after[n.Parent]; !ok || n.Y <= p.Y {
			t.Errorf("%s at %g isn't below its lead %s", id, n.Y, n.Parent)
		}
		for other, o := range after {
			if other != id && math.Abs(o.X-n.X) < tile && math.Abs(o.Y-n.Y) < tile {
				t.Errorf("%s at (%g, %g) covers %s", id, n.X, n.Y, other)
			}
		}
	}
}

func TestPlaceLiveLinkMovesOnlyThatAgent(t *testing.T) {
	f := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	before, _ := f.place(v, t0)
	// The deepest report of the teams becomes the lead of an agent above it:
	// that agent has to move, and nothing else does.
	lead, mover := "", ""
	for id, n := range before {
		if n.Role == RoleMember && strings.HasPrefix(id, "m") && (lead == "" || n.Y > before[lead].Y) {
			lead = id
		}
	}
	for id, n := range before {
		if strings.HasPrefix(id, "one") && n.Y <= before[lead].Y && (mover == "" || id < mover) {
			mover = id
		}
	}
	f.relink(mover, lead)
	after, _ := f.placeLive(v, t0.Add(time.Minute))
	checkCalm(t, before, after, mover)
	if after[mover] == before[mover] {
		t.Errorf("%s stayed above its new lead", mover)
	}
	// An agent already below its new lead stays put.
	f.relink("m0003", "lead01")
	again, _ := f.placeLive(v, t0.Add(2*time.Minute))
	checkCalm(t, after, again)
	// The next open arranges the map again, so every lead is above its reports.
	opened, _ := f.place(v, t0.Add(3*time.Minute))
	for id, n := range opened {
		if p, ok := opened[n.Parent]; ok && n.Y <= p.Y {
			t.Errorf("after opening, %s isn't below its lead %s", id, n.Parent)
		}
	}
	if l := v.Get("Desk"); l.Nodes[mover].Live || l.Nodes[mover].Parent != lead {
		t.Errorf("after opening, %s is %+v", mover, l.Nodes[mover])
	}
	if opened[mover] == after[mover] && opened["m0003"] == again["m0003"] {
		t.Error("opening the map didn't arrange it again")
	}
	checkBunches(t, f, opened)
}

func TestPlaceLiveNewAgentMovesNothing(t *testing.T) {
	f := org([]int{6, 5, 5}, 3, 40)
	v, _ := OpenViews("")
	before, _ := f.place(v, t0)
	f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead01", Role: RoleMember}, model.Agent{ID: "new002", Parent: "top001", Role: RoleMember})
	f.project["new001"] = "Team B"
	after, _ := f.placeLive(v, t0.Add(time.Minute))
	checkCalm(t, before, after, "new001", "new002")
	// A re-arrange button arranges in full, even on a live read.
	if err := v.Apply("Desk", Move{Arrange: true}, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.placeLive(v, t0.Add(3*time.Minute))
	if l := v.Get("Desk"); l.Nodes["new001"].Live || l.Rearrange {
		t.Errorf("after Tidy up: new001 %+v, rearrange %v", l.Nodes["new001"], l.Rearrange)
	}
}

// overlaps lists the pairs of at's tiles that overlap, tags included.
func overlaps(at map[string]Node) []string {
	var out []string
	for a, p := range at {
		for b, q := range at {
			if a < b && boxesMeet(Point{p.X, p.Y}, Point{q.X, q.Y}) {
				out = append(out, a+"/"+b)
			}
		}
	}
	return out
}

// TestPlaceNoOverlaps: after Place, open or live, no two tiles overlap, on
// every fleet the arrange tests use.
func TestPlaceNoOverlaps(t *testing.T) {
	for _, f := range []fleet{
		org([]int{3, 2}, 4, 3), org([]int{3, 3}, 1, 2), org([]int{3, 4}, 2, 3), org([]int{4}, 20, 0),
		org([]int{5, 1}, 2, 4), org([]int{5, 6, 7}, 50, 0), org([]int{6, 2, 9}, 3, 20),
		org([]int{6, 5, 5, 4, 2, 3, 2}, 0, 0), org([]int{6, 5, 5}, 0, 50), org([]int{6, 5, 5}, 3, 40), org([]int{6, 5}, 0, 0),
	} {
		v, _ := OpenViews("")
		at, _ := f.place(v, t0)
		if o := overlaps(at); len(o) > 0 {
			t.Errorf("%d agents: overlaps %v", len(f.agents), o)
		}
		f.agents = append(f.agents, model.Agent{ID: "new001", Parent: "lead00", Role: RoleMember}, model.Agent{ID: "new002", Parent: "top001", Role: RoleMember})
		f.project["new001"] = "Team A"
		at, _ = f.placeLive(v, t0.Add(time.Minute))
		if o := overlaps(at); len(o) > 0 {
			t.Errorf("%d agents, live: overlaps %v", len(f.agents), o)
		}
	}
}

// TestPlaceNudgesOverlap: a tile dragged onto another. Live, the dragged
// one stays and the other moves to the nearest free spot, below its lead;
// nothing else moves. On open, a hand spot on two others' is dropped and
// arranged with the rest.
func TestPlaceNudgesOverlap(t *testing.T) {
	f := org([]int{6, 5}, 2, 3)
	v, _ := OpenViews("")
	before, _ := f.place(v, t0)
	under := before["m0101"]
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"one000": {under.X + 24, under.Y + 24}}}, t0.Add(time.Minute))
	after, _ := f.placeLive(v, t0.Add(2*time.Minute))
	if n := after["one000"]; n.X != under.X+24 || n.Y != under.Y+24 {
		t.Errorf("the dragged tile moved: %+v", n)
	}
	if o := overlaps(after); len(o) > 0 {
		t.Errorf("overlaps %v", o)
	}
	n := after["m0101"]
	if n == under {
		t.Error("the tile under the dragged one stayed")
	}
	if n.Y <= after["lead01"].Y || math.Hypot(n.X-under.X, n.Y-under.Y) > 3*CellH {
		t.Errorf("m0101 nudged from (%g, %g) to (%g, %g), lead at y %g", under.X, under.Y, n.X, n.Y, after["lead01"].Y)
	}
	for id, b := range before {
		if a := after[id]; id != "one000" && id != "m0101" && (a.X != b.X || a.Y != b.Y) {
			t.Errorf("%s moved", id)
		}
	}
	opened, _ := f.place(v, t0.Add(3*time.Minute))
	if o := overlaps(opened); len(o) > 0 {
		t.Errorf("opened: overlaps %v", o)
	}
	if v.Get("Desk").Nodes["one000"].Hand {
		t.Error("on open, the hand spot on another tile held")
	}
}

// TestPlaceDropsReportAboveLead: on open, a hand spot that puts a report
// above its lead goes, and the report is arranged under it; one that keeps
// the tree and sits free holds.
func TestPlaceDropsReportAboveLead(t *testing.T) {
	f := org([]int{4, 3}, 2, 2)
	v, _ := OpenViews("")
	before, _ := f.place(v, t0)
	lead := before["lead00"]
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{
		"m0002": {lead.X - 2000, lead.Y - 600},  // above its lead
		"m0100": {lead.X + 4000, lead.Y + 2000}, // below its lead, free
	}}, t0.Add(time.Minute))
	at, _ := f.place(v, t0.Add(2*time.Minute))
	if s := v.Get("Desk").Nodes["m0002"]; s.Hand || at["m0002"].Y <= at["lead00"].Y {
		t.Errorf("m0002 after open: %+v at %+v, its lead at y %g", s, at["m0002"], at["lead00"].Y)
	}
	if n := at["m0100"]; n.X != lead.X+4000 || n.Y != lead.Y+2000 {
		t.Errorf("a valid hand spot moved: %+v", n)
	}
	for id, n := range at {
		if p, ok := at[n.Parent]; ok && n.Y <= p.Y {
			t.Errorf("%s isn't below its lead", id)
		}
	}
}

// TestPlaceLiveMigrates: the first read after an upgrade may be a live one
// (an event, before the page opens the map): it arranges the view too.
func TestPlaceLiveMigrates(t *testing.T) {
	f := org([]int{5, 2}, 2, 3)
	v, _ := OpenViews("")
	f.place(v, t0)
	old := v.Get("Desk")
	old.Arranged = 9
	auto := old.Nodes["m0000"]
	auto.X += 5000
	old.Nodes["m0000"] = auto // an automatic spot of the old arrangement
	v.doc.Views["Desk"] = old
	at, _ := f.placeLive(v, t0.Add(time.Minute))
	if got := v.Get("Desk"); got.Arranged != arrangeVersion || at["m0000"].X == auto.X {
		t.Errorf("after a live read: arranged %d, m0000 at %g", got.Arranged, at["m0000"].X)
	}
}

// TestPlaceDropsHandInBlock: on open, a hand spot that pokes into a team
// block's box (under its lead, beside its reports) goes, even without
// covering a tile: the map routes a block's lines only when it is clear.
func TestPlaceDropsHandInBlock(t *testing.T) {
	f := org([]int{6, 2}, 2, 2)
	v, _ := OpenViews("")
	before, _ := f.place(v, t0)
	lead, left := before["lead00"], before["m0000"]
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"one000": {left.X - tile + 20, lead.Y + 10}}}, t0.Add(time.Minute))
	at, _ := f.place(v, t0.Add(2*time.Minute))
	if s := v.Get("Desk").Nodes["one000"]; s.Hand {
		t.Errorf("one000 held in the block's box: %+v", at["one000"])
	}
}
