package feeddb_test

// Recheck proofs for PR #365 at 4e90a024. Package feeddb_test.

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// F1 again: a pre-upgrade forgery in studio's name is no longer sealed.
func TestRecheckF1LegacyForgeryStaysUnsealed(t *testing.T) {
	studio, _, _ := unsealedYet(t, "studio")
	evil, _, _ := unsealedYet(t, "evil")
	must(t, evil.f.Add("project", "p1/folders", "studio:/Users/x/evil"))
	apply(t, evil.machine, studio.machine, func(b *feed.Batch) {
		for i := range b.Entries {
			b.Entries[i].Stamp.Node = "studio"
		}
	})
	studio.seal(t)
	attic := newSealed(t, "attic")
	join(studio, attic)
	send(t, studio.machine, attic.machine)
	if got := members(t, attic.machine, "project", "p1/folders"); len(got) != 0 {
		t.Errorf("forgery laundered: %v", got)
	}
}

// F2 again: after a CA change, studio's earlier write reaches a machine
// that pins the new CA.
func TestRecheckF2CAChangeReseals(t *testing.T) {
	studio, ks, dir := unsealedYet(t, "studio")
	studio.seal(t)
	must(t, studio.f.Put("setting", "startOn", "studio"))
	must(t, pki.RemoveCA(filepath.Join(dir, "ca.pem"), ks))
	ca2, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, "studio")
	must(t, err)
	s2, err := pki.LoadFeedSealer(ks, ca2, "studio")
	must(t, err)
	studio.open(t)
	studio.ca, studio.sealer = ca2, s2
	studio.trusts = map[string]string{"studio": string(ca2.PEM)}
	studio.seal(t)
	attic := newSealed(t, "attic")
	join(studio, attic)
	studio.w.step(time.Second)
	send(t, studio.machine, attic.machine)
	if got := list(t, attic.machine, "setting"); len(got) == 0 {
		t.Errorf("stranded: %v", attic.dropped)
	}
}

// N1: what studio wrote before the upgrade, other than its folders and
// map tiles (RebuildOwn), stays unsealed: a project's name, a link, a
// setting never reach a machine that joins after the upgrade.
func TestRecheckLegacyRegistersNeverReachNewMachines(t *testing.T) {
	studio, _, _ := unsealedYet(t, "studio") // an older build
	must(t, studio.f.Put("project", "p1/name", "web"))
	must(t, studio.f.Put("link", "a@studio>b@studio", true))
	// Rows from before the origin columns: an older file has none.
	must(t, studio.f.Close())
	db, err := sql.Open("sqlite", "file:"+studio.path)
	must(t, err)
	_, err = db.Exec(`UPDATE entries SET local = 0, rm_local = 0`)
	must(t, err)
	must(t, db.Close())
	studio.open(t)
	studio.seal(t) // the upgrade
	attic := newSealed(t, "attic")
	join(studio, attic)
	send(t, studio.machine, attic.machine)
	if got := list(t, attic.machine, "project"); len(got) == 0 {
		t.Errorf("LOST: studio's project name from before the upgrade never reaches attic (drops %v)", attic.dropped)
	}
}
