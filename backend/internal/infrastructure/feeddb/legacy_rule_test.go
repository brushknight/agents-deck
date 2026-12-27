package feeddb_test

// A rule forged before the upgrade to seals.

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// A placement rule (setting startOn) forged in studio's name before
// the upgrade is "writer doesn't matter" (not replica.WriterMatters), so
// studio's upgrade adopts it: seals it with studio's key and marks it made
// on studio. Every machine then shows it as proven written by studio.
func TestLegacyForgedRuleIsAdoptedAsStudios(t *testing.T) {
	studio, _, _ := unsealedYet(t, "studio")
	evil, _, _ := unsealedYet(t, "evil")
	must(t, evil.f.Put("setting", "startOn", "evil"))
	apply(t, evil.machine, studio.machine, func(b *feed.Batch) {
		for i := range b.Entries {
			b.Entries[i].Stamp.Node = "studio"
		}
	})
	studio.seal(t) // the upgrade
	attic := newSealed(t, "attic")
	join(studio, attic)
	send(t, studio.machine, attic.machine)
	st, err := attic.f.ListStamped("setting")
	must(t, err)
	if s, ok := st["startOn"]; ok && s.Stamp.Node == "studio" && s.Proven {
		t.Errorf("ADOPTED: evil's forged start rule %s is proven studio's on attic", s.Value)
	}
}
