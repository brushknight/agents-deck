package records_test

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
)

// Workspace studio-attic; carol joined through studio and knows only it
// (no introductions yet). attic is a member, and rules send agents there.
// carol has no way to drop every rule for machines it doesn't know: only
// the rule it names goes, and studio keeps the other.
func TestRecheck3DropOnAPartlyJoinedMachine(t *testing.T) {
	studio, carol := newMachine(t, "studio", "carol"), newMachine(t, "carol", "studio")
	must(t, studio.settings.SetStartOn("attic"))
	must(t, studio.settings.SetStartTag("ios", "attic"))
	sync2(t, studio, carol)
	shown := carol.settings.Placement().Writers["ios"]
	dropped, skipped, err := carol.settings.DropRules([]placement.Confirm{{Rule: shown.Key, Stamp: shown.Stamp}})
	must(t, err)
	sync2(t, studio, carol)
	r := studio.settings.Placement()
	t.Logf("carol dropped %v (skipped %v); studio's rules now %+v", dropped, skipped, r)
	if len(dropped) != 1 || r.Default != "attic" || r.Tags["ios"] != "" {
		t.Errorf("an explicit drop should take only startByTag/ios, on studio too")
	}
}
