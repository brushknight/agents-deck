package deck

import (
	"context"
	"slices"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	queuerule "github.com/brushknight/agents-deck/backend/internal/domain/queue"
)

// DefaultStuckAfter is how long an agent may stay working or waiting with no
// status change before the deck calls it stuck.
const DefaultStuckAfter = 30 * time.Minute

// StuckEvery is how often WatchStuck looks for agents that became stuck (or
// stopped being stuck) with no other change.
const StuckEvery = 30 * time.Second

var stuckEvery = StuckEvery // tests shorten it

// Stuck says whether a has been working or waiting with no status change for
// after or longer, at now. after <= 0 turns it off. Only an agent whose turns
// the deck sees can be stuck: Claude, an agent in an app, a session mirrored
// from its tool's own logs. A tool without hooks the deck started in tmux
// (Codex, a shell) shows "running" until it exits, which says nothing.
func Stuck(a model.Agent, now time.Time, after time.Duration) bool {
	if after <= 0 || a.StatusSince.IsZero() {
		return false
	}
	if !a.External && !queuerule.Trusts(a) {
		return false
	}
	if a.Status != model.Running && a.Status != model.Waiting {
		return false
	}
	return now.Sub(a.StatusSince) >= after
}

// WatchStuck tells every screen when the set of stuck agents changes. An
// agent turns stuck by time passing, with no event of its own, so something
// has to look. It runs until ctx ends.
func (m *Model) WatchStuck(ctx context.Context) {
	t := time.NewTicker(stuckEvery)
	defer t.Stop()
	last := m.stuckIDs()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if now := m.stuckIDs(); !slices.Equal(now, last) {
				last = now
				m.agents.Touch()
			}
		}
	}
}

// stuckIDs is the ids of this machine's stuck agents, in slot order.
func (m *Model) stuckIDs() []string {
	var ids []string
	for _, a := range m.LocalSnapshot().Agents {
		if a.Stuck {
			ids = append(ids, a.ID)
		}
	}
	return ids
}
