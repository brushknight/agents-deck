package diagnostics

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
)

// P2-a: a machine that joined a minute ago sees an older member it hasn't
// linked with yet (its introduction is still under way): the member's
// record is a month old, so the doctor warns at once, dated a month back.
func TestPolishFreshJoinWarnsAtOnce(t *testing.T) {
	now := time.Now()
	f := deckfacts.WorkspaceFacts{Now: now, Version: "0.8.0",
		Peers:   []deckfacts.PeerWorkspace{{Machine: "attic", Version: "0.8.0", Joined: now.Add(-time.Minute)}},
		Members: []deckfacts.PendingMember{{Machine: "loft", State: "joining", By: "attic", Since: now.Add(-30 * 24 * time.Hour)}}}
	if got := WorkspaceProblemsOf(f); len(got) != 0 {
		t.Errorf("a minute after joining: %+v", got)
	}
}
