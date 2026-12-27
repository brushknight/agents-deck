package feeddb_test

// Recheck 3 proof (#365 at b6156465). Package feeddb_test.

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// Recheck 3: an AnyWriter key (project name) forged before the upgrade is
// adopted; it carries no writer-dependent meaning, so attribution alone.
func TestRC3AdoptedAnyWriterOnlyAttribution(t *testing.T) {
	studio, _, _ := unsealedYet(t, "studio")
	evil, _, _ := unsealedYet(t, "evil")
	must(t, evil.f.Put("setting", "startTag/gpu", "evil"))
	apply(t, evil.machine, studio.machine, func(b *feed.Batch) {
		for i := range b.Entries {
			b.Entries[i].Stamp.Node = "studio"
		}
	})
	studio.seal(t)
	attic := newSealed(t, "attic")
	join(studio, attic)
	send(t, studio.machine, attic.machine)
	if st, _ := attic.f.ListStamped("setting"); st["startTag/gpu"].Proven {
		t.Errorf("a forged start-tag rule adopted")
	}
}

// keys_test mutations (records/settings.go, appended): M1 PutOp(CollSettings, "startOnNew", v) -> caught; M2 k := "startOnNew"; PutOp(CollSettings, k, v) -> NOT caught; M3 "startTag/"+tag -> caught; M4 c := CollSettings; PutOp(c, "startOnNew", v) -> NOT caught
