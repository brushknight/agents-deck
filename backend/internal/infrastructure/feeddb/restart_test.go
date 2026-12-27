package feeddb_test

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// A restart seals nothing again: the CA signs the feed key's binding
// afresh at every start, but the seals made on the last start are still
// this machine's, so nothing is written and nothing is sent again.
func TestSealRestartWritesNothing(t *testing.T) {
	studio, ks, _ := unsealedYet(t, "studio")
	studio.seal(t)
	must(t, studio.f.Put("setting", "startOn", "studio"))
	must(t, studio.f.Put("project", "p1/name", "web"))
	must(t, studio.f.Add("project", "p1/folders", "studio:/Users/x/web"))
	must(t, studio.f.Remove("project", "p1/folders", "studio:/Users/x/web"))
	before, err := studio.f.Seq()
	must(t, err)

	for i := 0; i < 2; i++ { // two restarts
		again, err := pki.LoadFeedSealer(ks, studio.ca, "studio")
		must(t, err)
		studio.open(t)
		studio.sealer = again
		studio.seal(t)
		if after, err := studio.f.Seq(); err != nil || after != before {
			t.Fatalf("restart %d: seq %d, was %d (%v): it sealed its entries again", i+1, after, before, err)
		}
	}
}
