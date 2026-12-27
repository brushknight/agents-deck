package node

// Recheck 3 proofs (P4 #355 at a2428457), adapted: a removal naming
// another CA is refused. Uses rc2Setup from recheck2_test.go.

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The remover used to pick the CA fingerprint in its removal record. Evil
// removes studio naming its own fake CA, then brings "studio" back fresh
// with that CA. Now the removal is refused (and audited), since attic
// lists studio with another CA, and studio stays with its own.
func TestRC3ComebackSilentWithRemovalNamingTheNewCA(t *testing.T) {
	attic, _, evil, studioFP, fakePEM, _ := rc2Setup(t)
	fakeCert, err := parseCert([]byte(fakePEM))
	if err != nil {
		t.Fatal(err)
	}
	rm, err := evil.removal("studio", pki.Fingerprint(fakeCert.Raw)) // not studio's real CA
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(rm); ok || !errors.Is(err, errRemovalOtherCA) {
		t.Fatalf("a removal naming another CA: %v %v, want refused", ok, err)
	}
	b, _ := os.ReadFile(attic.Audit.Path)
	if !strings.Contains(string(b), `"removal-conflict"`) {
		t.Errorf("the refused removal isn't audited: %s", b)
	}
	time.Sleep(5 * time.Millisecond)
	r, err := evil.record("studio", fakePEM, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: r})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	if code != 409 {
		t.Errorf("reintroduce over a live studio: %d %v, want 409", code, out)
	}
	for _, mb := range attic.Members() {
		if mb.Name == "studio" && mb.CAFingerprint != studioFP {
			t.Errorf("SILENT: studio is listed with another CA")
		}
	}
}

// What was noted about a name stays when it is removed: a later removal
// doesn't erase the comeback or the conflicts.
func TestRC3NotesOutliveARemoval(t *testing.T) {
	attic, _, evil, studioFP, fakePEM, _ := rc2Setup(t)
	time.Sleep(5 * time.Millisecond)
	forged, err := evil.record("studio", fakePEM, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = attic.takeMember(forged) // a conflict, noted
	rm, err := evil.removal("studio", studioFP)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(rm); !ok || err != nil {
		t.Fatalf("evil's removal of studio: %v %v", ok, err)
	}
	time.Sleep(5 * time.Millisecond)
	back, err := evil.record("studio", fakePEM, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(back); !ok || err != nil {
		t.Fatalf("comeback: %v %v", ok, err)
	}
	rm2, err := evil.removal("studio", fakeFP(t, fakePEM))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if ok, err := attic.takeMember(rm2); !ok || err != nil {
		t.Fatalf("second removal: %v %v", ok, err)
	}
	n := attic.Notes()["studio"]
	if len(n.Returned) != 1 || len(n.Conflicts) != 1 {
		t.Errorf("after a later removal: %d comebacks, %d conflicts noted, want 1 and 1", len(n.Returned), len(n.Conflicts))
	}
}

func fakeFP(t *testing.T, caPEM string) string {
	t.Helper()
	c, err := parseCert([]byte(caPEM))
	if err != nil {
		t.Fatal(err)
	}
	return pki.Fingerprint(c.Raw)
}
