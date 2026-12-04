package teams

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// TreeOpts narrows Tree: Project keeps only that project's agents (its name
// in any case, or its id) and the leads above them; ProblemsOnly keeps only
// stuck, error and orphan agents and the leads above them.
type TreeOpts struct {
	Project      string
	ProblemsOnly bool
}

// Tree is the hierarchy as plain text, for MCP's get_hierarchy: one line per
// agent (about 15 tokens), indented under its lead, team names as headings,
// and a line of orphans. Agents the file doesn't name sit under the root; with
// no root they come last, marked "solo". The agents are already placed (Place).
//
//	lead k3f9a2 "Night shift" idle
//	  Garden app
//	    m7q2xd "Garden lead" working
//	      p4n8sa "Garden engineer" waiting 34m  stuck
//	  w9e1ka "Research" idle
//	orphans: r2v6tc "Garden design" (Garden app: lead m7q2xd gone)
func Tree(f File, agents []model.Agent, o TreeOpts, now time.Time) string {
	byID := make(map[string]model.Agent, len(agents))
	for _, a := range agents {
		byID[a.ID] = a
	}
	keep := map[string]bool{} // agents shown, with the leads above them
	for _, a := range agents {
		if !matches(a, o) {
			continue
		}
		for id, n := a.ID, 0; id != "" && !keep[id] && n <= MaxAgents; n++ {
			keep[id] = true
			id = byID[id].Parent
		}
	}
	children := map[string][]string{}
	for _, a := range agents {
		if a.Parent != "" && !a.Orphan {
			children[a.Parent] = append(children[a.Parent], a.ID)
		}
	}
	for k := range children {
		sort.Strings(children[k])
	}
	teamOf := map[string]string{} // lead -> team name
	for _, t := range f.Teams {
		teamOf[t.Lead] = t.Name
	}

	var b strings.Builder
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if !keep[id] || depth > 64 {
			return
		}
		if name := teamOf[id]; name != "" && id != f.Root {
			fmt.Fprintf(&b, "%s%s\n", indent(depth), name)
			depth++
		}
		a := byID[id]
		prefix := ""
		if id == f.Root {
			prefix = "lead "
		}
		fmt.Fprintf(&b, "%s%s%s\n", indent(depth), prefix, treeLine(a, now))
		for _, c := range children[id] {
			walk(c, depth+1)
		}
	}
	var tops, solos []string
	for _, a := range agents {
		switch {
		case a.Orphan:
		case a.Parent == "" && a.Role == RoleSolo && a.ID != f.Root:
			solos = append(solos, a.ID)
		case a.Parent == "" || byID[a.Parent].ID == "":
			tops = append(tops, a.ID)
		}
	}
	sort.Strings(tops)
	sort.Strings(solos)
	rootLive := f.Root != "" && byID[f.Root].ID != ""
	for _, id := range tops {
		walk(id, 0)
	}
	soloDepth := 0
	if rootLive {
		soloDepth = 1
	}
	for _, id := range solos {
		if keep[id] {
			fmt.Fprintf(&b, "%s%s  solo\n", indent(soloDepth), treeLine(byID[id], now))
		}
	}
	var orphans []string
	for _, a := range agents {
		if a.Orphan && keep[a.ID] {
			orphans = append(orphans, a.ID+" "+strconv.Quote(a.Title)+" ("+orphanWhy(f, a)+")")
		}
	}
	sort.Strings(orphans)
	if len(orphans) > 0 {
		b.WriteString("orphans: " + strings.Join(orphans, ", ") + "\n")
	}
	if b.Len() == 0 {
		return "no agents\n"
	}
	return b.String()
}

func matches(a model.Agent, o TreeOpts) bool {
	if o.Project != "" && (a.Project == nil || a.Project.ID != o.Project && !strings.EqualFold(a.Project.Name, o.Project)) {
		return false
	}
	return !o.ProblemsOnly || a.Stuck || a.Orphan || a.Status == model.Error
}

func indent(depth int) string { return strings.Repeat("  ", depth) }

// treeLine is one agent: id, title, status, how long it has waited or been
// stuck, and the marks.
func treeLine(a model.Agent, now time.Time) string {
	status := string(a.Status)
	if a.Status == model.Running {
		status = "working"
	}
	s := a.ID + " " + strconv.Quote(a.Title) + " " + status
	if (a.Status == model.Waiting || a.Stuck) && !a.StatusSince.IsZero() {
		s += " " + shortFor(now.Sub(a.StatusSince))
	}
	if a.Stuck {
		s += "  stuck"
	}
	return s
}

// shortFor is a duration in the largest whole unit: 45s, 34m, 3h, 2d.
func shortFor(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}

// orphanWhy says why a is an orphan: its project's team, and that its lead
// is gone or that it has none.
func orphanWhy(f File, a model.Agent) string {
	team := ""
	if a.Project != nil {
		for _, t := range f.Teams {
			if strings.EqualFold(t.Project, a.Project.Name) || t.Project == a.Project.ID {
				team = t.Name
				break
			}
		}
	}
	why := "no lead"
	if a.Parent != "" {
		why = "lead " + a.Parent + " gone"
	}
	if team == "" {
		return why
	}
	return team + ": " + why
}
