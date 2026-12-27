package records_test

import (
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
)

// failingTrust keeps nothing: every save fails, as a full disk would.
type failingTrust struct{}

func (failingTrust) Load() (map[string]records.Trusted, error) { return nil, nil }
func (failingTrust) Save(map[string]records.Trusted) error {
	return errors.New("made-up: the disk is full")
}

// A confirm whose save fails says so and trusts nothing, in memory either:
// what this machine trusts is what its file says, so a restart can't
// trust less than the screen showed.
func TestTrustNotChangedWhenItsSaveFails(t *testing.T) {
	studio, evil := newMachine(t, "studio", "evil"), newMachine(t, "evil", "studio")
	studio.settings.KeepTrust(failingTrust{})
	must(t, evil.settings.SetStartOn("evil"))
	sync2(t, studio, evil)
	shown := studio.settings.Placement().Writers[""]
	if shown.Trusted {
		t.Fatal("trusted before the confirm")
	}
	if _, _, err := studio.settings.ConfirmRules([]placement.Confirm{{Rule: "startOn", Stamp: shown.Stamp}}); err == nil {
		t.Error("a confirm that wasn't saved says nothing")
	}
	if studio.settings.Placement().Writers[""].Trusted {
		t.Error("trusted in memory, though its file doesn't say so")
	}
}
