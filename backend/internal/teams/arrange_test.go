package teams

import (
	"cmp"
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
	m := BuildMap(Empty(), f.agents, "Desk")
	for i := range m.Nodes {
		if f.named[m.Nodes[i].ID] || m.Nodes[i].Role == RoleLead || f.project[m.Nodes[i].Parent] != "" {
			m.Nodes[i].DefaultParent = false
		}
	}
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
	_ = v.Apply("Desk", Move{Nodes: map[string]Point{"m0101": {5004, 5004}}}, t0.Add(time.Minute))
	f.agents = append(f.agents, model.Agent{ID: "m0103", Parent: "lead01", Role: RoleMember})
	f.project["m0103"] = "Team B"
	at, _ := f.place(v, t0.Add(2*time.Minute))
	checkBunches(t, f, at, "m0101")
	if n := at["m0101"]; n.X != 5004 || n.Y != 5004 {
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
	// channel right under it and then down (the design): one of those may cross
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
		if n.DefaultParent {
			// the design: down the gutter right under the top agent to band B,
			// whose bus the map draws; the gutter passes over no tile above it.
			bandB := n.Y
			for _, o := range at {
				if o.DefaultParent && o.Parent == "top001" {
					bandB = math.Min(bandB, o.Y)
				}
			}
			for other, o := range at {
				if other != "top001" && px > o.X && px < o.X+tile && o.Y < bandB && o.Y+tile > run {
					out = append(out, fmt.Sprintf("the gutter to %s passes over %s", id, other))
				}
			}
			continue
		}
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
			// Band B (the top agent's default reports) is centred under it.
			x0, x1 := math.Inf(1), math.Inf(-1)
			for _, n := range at {
				if n.DefaultParent && n.Parent == "top001" && !strings.HasPrefix(f.project[n.ID], "Team") { // a team's orphans sit beside it
					x0, x1 = math.Min(x0, n.X), math.Max(x1, n.X+tile)
				}
			}
			if c := at["top001"].X + tile/2; !math.IsInf(x0, 1) && math.Abs(c-(x0+x1)/2) > CellW/2+unit {
				t.Errorf("the top agent's centre is at %g, band B's at %g", c, (x0+x1)/2)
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
	// block, level with its first row of reports (the design).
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
	if c := columns(at, loose); c > freeCols(len(loose)) {
		t.Errorf("%d agents with no project take %d columns", len(loose), c)
	}
}

func TestArrangeFit(t *testing.T) {
	// Three teams and 50 agents with no project, laid out as the design: 0.414
	// at 1920x1080 and 0.394 on a desk screen with the sidebar (the
	// arrangements before it, which searched for the best fit, made 0.477).
	f := org([]int{5, 6, 7}, 50, 0)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	if s := fitScale(at, 1920, 1080); s < 0.41 {
		t.Errorf("fitted at 1920x1080: %.3f", s)
	}
	if s := fitScale(at, 1712, 1036); s < 0.39 {
		t.Errorf("fitted on a desk screen: %.3f", s)
	}
}

func TestArrangeCompact(t *testing.T) {
	// the design: two columns of reports,
	// one each side of a centre channel, the lead centred on it; rows fill
	// inner left, then inner right, 192 apart. Six reports: a trunk of 4, so
	// 4 x 12 + 2 x 24 = 96, an odd number of units: 120. Two: 72.
	f := org([]int{6, 2, 9}, 3, 20)
	v, _ := OpenViews("")
	at, _ := f.place(v, t0)
	want := map[string][][2]float64{
		"lead00": {{-120, 192}, {120, 192}, {-120, 384}, {120, 384}, {-120, 576}, {120, 576}},
		"lead01": {{-96, 192}, {96, 192}},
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
	// Nine reports take the wide block: four columns, 48 apart.
	xs := map[float64]bool{}
	for i := range 9 {
		xs[at[fmt.Sprintf("m02%02d", i)].X-at["lead02"].X] = true
	}
	in := 120/2.0 + tile/2 // a tile beside the channel (5 x 12 + 2 x 24 = 108, so 120), from the lead's left
	// The ninth, alone in the last row, sits centred under the lead.
	if len(xs) != 5 || !xs[-in] || !xs[-in-168] || !xs[in] || !xs[in+168] || !xs[0] {
		t.Errorf("nine reports at %v from their lead", xs)
	}
}

// TestArrangeLoneLastReport: a team of five has two rows of two and its fifth report centred under the lead,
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
	// no project and one in a project with no lead. They go in band A, right
	// under the top agent (the design), apart from their projects' clusters;
	// no default report sits above one of them in its column.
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
	checkBunches(t, f, at, "own100")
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

// TestArrangeNewTeam: the team file gives agents a new lead after they were
// moved by hand. Their tiles stay where they were dropped (the lines go to
// them), and a change back keeps them too.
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
	hand := map[string]Point{}
	for _, id := range []string{"one000", "one001", "one002", "one003"} {
		s := v.Get("Desk").Nodes[id]
		hand[id] = Point{s.X, s.Y}
	}
	keptDrops := func(when string) {
		t.Helper()
		l := v.Get("Desk")
		for id, p := range hand {
			if s := l.Nodes[id]; !s.Hand || s.X != p.X || s.Y != p.Y {
				t.Errorf("%s: %s's spot %+v, want kept where it was dropped, at %v", when, id, s, p)
			}
		}
	}
	f.place(v, t0.Add(3*time.Minute))
	keptDrops("relinked")
	if s := v.Get("Desk").Nodes["one001"]; s.Parent != "one000" {
		t.Errorf("one001's spot says parent %q, want one000", s.Parent)
	}
	// And a change back keeps them too.
	for i := range f.agents {
		if f.agents[i].Parent == "one000" {
			f.agents[i].Parent = "lead01"
		}
	}
	f.place(v, t0.Add(4*time.Minute))
	keptDrops("linked back")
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
	// top agent's reports: the design puts the teams in one row (band A), the
	// named three in its middle, and every child below its parent.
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
		if a.Role == RoleLead && a.Parent == "top001" || f.named[a.ID] {
			tiers[at[a.ID].Y] = true
		}
	}
	if len(tiers) != 1 {
		t.Errorf("the seven teams' leads and the named three sit in %d rows", len(tiers))
	}
	// The named three in the middle: the gutter under the top agent between them.
	top := at["top001"].X + tile/2
	l, r := 0, 0
	for id := range f.named {
		if f.named[id] && at[id].X+tile/2 < top {
			l++
		} else if f.named[id] {
			r++
		}
	}
	if l != 2 || r != 1 {
		t.Errorf("the named three: %d left of the top agent, %d right", l, r)
	}
	if s := fitScale(at, 1920, 1080); s < 0.40 {
		t.Errorf("fitted at 1920x1080: %.3f", s)
	}
	if s := fitScale(at, 1712, 1036); s < 0.40 {
		t.Errorf("fitted on a desk screen: %.3f", s)
	}
	t.Logf("fit %.3f at 1920x1080, %.3f on a desk", fitScale(at, 1920, 1080), fitScale(at, 1712, 1036))
}

// TestArrangeGrid: every tile's centre sits on the 24 grid, after open and
// after a drop and a new agent, on every fleet the arrange tests use.
func TestArrangeGrid(t *testing.T) {
	onGrid := func(what string, at map[string]Node) {
		t.Helper()
		for id, n := range at {
			if math.Mod(n.X+tile/2, unit) != 0 || math.Mod(n.Y+tile/2, unit) != 0 {
				t.Errorf("%s: %s at (%g, %g): its centre is off the grid", what, id, n.X, n.Y)
			}
		}
	}
	for _, f := range []fleet{org([]int{6, 2, 9}, 3, 20), org([]int{5, 6, 7}, 50, 0), org([]int{6, 5, 5, 4, 2, 3, 2}, 5, 11), org(nil, 0, 7), org([]int{3}, 0, 0)} {
		v, _ := OpenViews("")
		at, _ := f.place(v, t0)
		onGrid("arranged", at)
		_ = v.Apply("Desk", Move{Nodes: map[string]Point{f.agents[1].ID: {1001, -333}}}, t0.Add(time.Minute))
		f.agents = append(f.agents, model.Agent{ID: "new001", Parent: f.agents[1].ID, Role: RoleMember})
		at, _ = f.place(v, t0.Add(2*time.Minute))
		onGrid("again", at)
	}
}

// TestArrangeGold: the bands of the design. The top agent on top; band A
// 144 under it, one row: the top agent's named reports in the middle, a
// gutter of 96 under the top agent, the teams outwards in the team file's
// order, 96 apart; band B 144 under band A's lowest tile, centred.
func TestArrangeGold(t *testing.T) {
	f := org([]int{5, 3, 4, 2}, 0, 9)
	f.named = map[string]bool{"one000": true, "one001": true, "one002": true}
	for i := range 3 {
		f.agents = append(f.agents, model.Agent{ID: fmt.Sprintf("one%03d", i), Parent: "top001", Role: RoleMember})
	}
	m := BuildMap(Empty(), f.agents, "Desk")
	for i := range m.Nodes {
		if f.named[m.Nodes[i].ID] || m.Nodes[i].Role == RoleLead {
			m.Nodes[i].DefaultParent = false
		}
	}
	m.order = []string{"lead03", "lead00", "lead02", "lead01"} // the team file's order
	v, _ := OpenViews("")
	v.Place("Desk", &m, f.project, t0)
	at := map[string]Node{}
	for _, n := range m.Nodes {
		at[n.ID] = n
	}
	top := at["top001"]
	bandA := top.Y + tile + bandGap
	type span struct {
		id     string
		x0, x1 float64
	}
	var row []span
	bottomA := 0.0
	for _, id := range []string{"lead00", "lead01", "lead02", "lead03", "one000", "one001", "one002"} {
		if at[id].Y != bandA {
			t.Errorf("%s at y %g, band A at %g", id, at[id].Y, bandA)
		}
		x0, x1 := at[id].X, at[id].X+tile
		for _, n := range at {
			if n.Parent == id {
				x0, x1 = math.Min(x0, n.X), math.Max(x1, n.X+tile)
				bottomA = math.Max(bottomA, n.Y+tile)
			}
		}
		row = append(row, span{id, x0, x1})
	}
	slices.SortFunc(row, func(a, b span) int { return cmp.Compare(a.x0, b.x0) })
	var order []string
	for i, s := range row {
		order = append(order, s.id)
		if i > 0 {
			gap := s.x0 - row[i-1].x1
			want := itemGap
			if row[i-1].x1 < top.X+tile/2 && s.x0 > top.X+tile/2 {
				want = itemGap // the gutter under the top agent
				if c := (row[i-1].x1 + s.x0) / 2; math.Abs(c-(top.X+tile/2)) > unit/2 {
					t.Errorf("the gutter's centre at %g, the top agent's at %g", c, top.X+tile/2)
				}
			}
			if math.Abs(gap-want) > unit {
				t.Errorf("%s to %s: %g apart, want %g", row[i-1].id, s.id, gap, want)
			}
		}
	}
	// The teams split where the sides come out most even; the file's order left to right.
	want := []string{"lead03", "lead00", "one001", "one000", "one002", "lead02", "lead01"}
	if !slices.Equal(order, want) {
		t.Errorf("band A: %v, want %v", order, want)
	}
	for id, n := range at {
		if n.DefaultParent && n.Parent == "top001" && n.Y < bottomA+bandGap {
			t.Errorf("%s at y %g, above band B (%g)", id, n.Y, bottomA+bandGap)
		}
	}
}

// TestArrangeGoldRows pins the design's rows: the top agent's
// centre at y 72, band A's at 336, a team's rows 192 apart centre to
// centre, and band B's first row 144 under band A's lowest tile, on the grid.
func TestArrangeGoldRows(t *testing.T) {
	f := org([]int{5, 3}, 0, 9)
	m := BuildMap(Empty(), f.agents, "Desk")
	for i := range m.Nodes {
		if m.Nodes[i].Role == RoleLead {
			m.Nodes[i].DefaultParent = false
		}
	}
	v, _ := OpenViews("")
	v.Place("Desk", &m, f.project, t0)
	cy := map[string]float64{}
	for _, n := range m.Nodes {
		cy[n.ID] = n.Y + tile/2
	}
	if cy["top001"] != 72 {
		t.Errorf("the top agent's centre at y %g, want 72", cy["top001"])
	}
	for _, id := range []string{"lead00", "lead01"} {
		if cy[id] != 336 {
			t.Errorf("%s's centre at y %g, want 336", id, cy[id])
		}
	}
	// lead00's five reports: rows at 528, 720 and 912.
	for i, want := range []float64{528, 528, 720, 720, 912} {
		if id := fmt.Sprintf("m00%02d", i); cy[id] != want {
			t.Errorf("%s's centre at y %g, want %g", id, cy[id], want)
		}
	}
	rows := map[float64]bool{}
	for i := range 9 {
		rows[cy[fmt.Sprintf("loose%d", i)]] = true
	}
	first := math.Inf(1)
	for y := range rows {
		first = math.Min(first, y)
	}
	if want := 912 + tile/2 + bandGap + tile/2; first != want {
		t.Errorf("band B's first row at y %g, want %g", first, want)
	}
	for y := range rows {
		if math.Mod(y-first, CellH) != 0 || math.Mod(y, unit) != 0 {
			t.Errorf("a band B row at y %g: not 192 apart from %g, or off the grid", y, first)
		}
	}
}
