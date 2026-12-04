package teams

import (
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// Roles an agent has in the hierarchy (Agent.role).
const (
	RoleLead   = "lead"   // the root, a team's lead, or anyone with reports
	RoleMember = "member" // has a parent
	RoleSolo   = "solo"   // not in the team file: drawn on its own under the root
)

// DefaultStuckAfter is how long an agent may stay working or waiting with no
// status change before the deck calls it stuck.
const DefaultStuckAfter = 30 * time.Minute

// Stuck says whether a has been working or waiting with no status change for
// after or longer, at now. after <= 0 turns it off.
func Stuck(a model.Agent, now time.Time, after time.Duration) bool {
	if after <= 0 || a.StatusSince.IsZero() {
		return false
	}
	if a.Status != model.Running && a.Status != model.Waiting {
		return false
	}
	return now.Sub(a.StatusSince) >= after
}

// Place gives every agent its parent, role and orphan mark from the file.
// Agents the file doesn't name are solo, with no parent. An orphan is an
// agent in a project that has a team, whose parent is gone, or that has no
// parent at all when it should (it isn't the root or a lead).
func Place(f File, agents []model.Agent) {
	parents, err := f.Parents()
	if err != nil {
		parents = map[string]string{} // a file that doesn't check was never saved
	}
	live := make(map[string]bool, len(agents))
	for _, a := range agents {
		live[a.ID] = true
	}
	leads := f.leads()
	teamed := map[string]bool{} // project names (lower case) and ids that have a team
	for _, t := range f.Teams {
		teamed[strings.ToLower(t.Project)] = true
	}
	for i := range agents {
		a := &agents[i]
		a.Parent = parents[a.ID]
		switch {
		case leads[a.ID]:
			a.Role = RoleLead
		case a.Parent != "":
			a.Role = RoleMember
		default:
			a.Role = RoleSolo
		}
		a.Orphan = false
		if a.ID == f.Root || a.Project == nil {
			continue
		}
		if !teamed[strings.ToLower(a.Project.Name)] && !teamed[strings.ToLower(a.Project.ID)] {
			continue
		}
		if a.Parent != "" {
			a.Orphan = !live[a.Parent]
		} else {
			a.Orphan = !leads[a.ID]
		}
	}
}
