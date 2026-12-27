package feeddb_test

// Review proofs for the feed seals: an upgrade never seals what another
// machine forged before it, and a CA change doesn't strand old seals.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// unsealedYet is a machine on an older build: a CA and a feed key on disk,
// but its feed neither seals nor checks (UseSeals not called yet).
func unsealedYet(t *testing.T, name string) (*sealedMachine, pki.Keystore, string) {
	t.Helper()
	dir := t.TempDir()
	ks := pki.FileKeystore{Dir: filepath.Join(dir, "keys")}
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, name)
	must(t, err)
	s, err := pki.LoadFeedSealer(ks, ca, name)
	must(t, err)
	return &sealedMachine{machine: newMachine(t, name), ca: ca, sealer: s, trusts: map[string]string{name: string(ca.PEM)}}, ks, dir
}

// F1: an entry another machine forged in studio's name before the upgrade
// (taken in unchecked by the older build) is not sealed by studio's own
// key on its first start: it has no origin here, so it stays unsealed and
// no machine counts it as studio's.
func TestReviewUpgradeSealsALegacyForgery(t *testing.T) {
	studio, _, _ := unsealedYet(t, "studio")
	evil, _, _ := unsealedYet(t, "evil")

	// Before the upgrade: evil adds a folder and rewrites the stamp to studio.
	must(t, evil.f.Add("project", "p1/folders", "studio:/Users/x/evil"))
	apply(t, evil.machine, studio.machine, func(b *feed.Batch) {
		for i := range b.Entries {
			b.Entries[i].Stamp.Node = "studio"
		}
	})

	// The upgrade: studio seals "its own" unsealed entries.
	studio.seal(t)
	attic := newSealed(t, "attic")
	join(studio, attic)
	send(t, studio.machine, attic.machine)

	// The forgery stays unsealed: attic leaves it out.
	if len(attic.dropped) != 1 || dropsOf(attic, replica.ErrUnsealed) != 1 {
		t.Errorf("dropped: %v, want the forgery left out as unsealed", attic.dropped)
	}
	by, err := attic.f.MembersBy("project", "p1/folders")
	must(t, err)
	if len(by) == 1 && len(by[0].By) == 1 && by[0].By[0] == "studio" {
		t.Errorf("LAUNDERED: evil's pre-upgrade forgery is now sealed by studio and proven on attic: %+v", by)
	}
}

// F2: after the CA changes (devices reset keeps feed.db and the feed key),
// studio's earlier entries keep seals bound by the old CA. UseSeals only
// reseals entries with no seal, so a machine that pins the new CA drops
// all of them as forged, and they never come back.
func TestReviewCAChangeStrandsOldSeals(t *testing.T) {
	studio, ks, dir := unsealedYet(t, "studio")
	studio.seal(t)
	must(t, studio.f.Put("setting", "startOn", "studio"))

	// agentctl devices reset: the CA goes; feed.db and feed-key stay.
	must(t, pki.RemoveCA(filepath.Join(dir, "ca.pem"), ks))
	ca2, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, "studio")
	must(t, err)
	s2, err := pki.LoadFeedSealer(ks, ca2, "studio")
	must(t, err)
	studio.open(t) // restart
	studio.ca, studio.sealer = ca2, s2
	studio.trusts = map[string]string{"studio": string(ca2.PEM)}
	studio.seal(t)

	attic := newSealed(t, "attic") // joins (again) and pins the new CA
	join(studio, attic)
	studio.w.step(time.Second)
	send(t, studio.machine, attic.machine)
	if got := list(t, attic.machine, "setting"); len(got) == 0 {
		t.Errorf("STRANDED: studio's earlier write never reaches attic; drops %v (bad seal: %d)",
			attic.dropped, dropsOf(attic, replica.ErrBadSeal))
	}
}
