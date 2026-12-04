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
	RoleSolo   = "solo"   // no parent: only when the file has no root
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
// Every agent reports to someone: an agent the file doesn't name reports to
// the root (a member). With no root, it has no parent (solo).
//
// An orphan is an agent whose parent, named in the file, is gone. A parent
// by default (the root) never makes an orphan. With no root, an agent in a
// project that has a team, with no parent and not a lead, is an orphan too.
func Place(f File, agents []model.Agent) {
	parents, err := f.Parents()
	explicit, _ := f.explicit()
	if err != nil {
		parents, explicit = map[string]string{}, map[string]string{} // a file that doesn't check was never saved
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
		if a.Parent == "" && f.Root != "" && a.ID != f.Root {
			a.Parent = f.Root
		}
		switch {
		case leads[a.ID]:
			a.Role = RoleLead
		case a.Parent != "":
			a.Role = RoleMember
		default:
			a.Role = RoleSolo
		}
		a.Orphan = false
		if a.ID == f.Root {
			continue
		}
		if p, ok := explicit[a.ID]; ok {
			a.Orphan = !live[p]
			continue
		}
		if f.Root != "" || a.Parent != "" || leads[a.ID] || a.Project == nil {
			continue
		}
		a.Orphan = teamed[strings.ToLower(a.Project.Name)] || teamed[strings.ToLower(a.Project.ID)]
	}
}
