package node

// Recheck 2 proofs (#366 at 9dea4daf), adapted: a record's CA is
// trust-on-first-use, and a dispute is kept in members.json.

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// Evil introduces "studio" with its own CA before the honest record
// reaches attic (attic was out of reach of garage, say). The honest record
// then conflicts and studio is disputed: no CA. But the dispute lives in
// memory only: after attic restarts, studio's listed record (evil's, the
// first) gives its CA again, until a conflicting record comes once more.
func TestRC2DisputeForgottenOnRestart(t *testing.T) {
	attic, garage, evil, studio := sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "evil"), sealedNamed(t, "studio")
	fake := sealedNamed(t, "studio")
	attic.Devices = &devices.Registry{Path: filepath.Join(attic.Dir, "devices.json"), Files: filestore.JSON{}}
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	fr, err := evil.record("studio", string(fake.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: fr})
	if code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body); code != 200 {
		t.Fatalf("pre-emptive introduction: %d %v", code, out)
	}
	// Decision: a record's CA is trust-on-first-use (documented). Before
	// the honest record arrives, attic checks studio against evil's CA;
	// the conflict that follows makes studio disputed, and shown.
	if attic.feedCAs()["studio"] != string(fake.CA.PEM) {
		t.Fatal("setup: the first record's CA is taken")
	}
	time.Sleep(5 * time.Millisecond)
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = attic.takeMember(r) // conflict: disputed
	if _, ok := attic.feedCAs()["studio"]; ok {
		t.Fatal("setup: studio should be disputed now")
	}
	// attic restarts: a new Manager on the same files.
	again := &Manager{Name: "attic", CA: attic.CA, Path: attic.Path, Audit: attic.Audit}
	again.Dir = attic.Dir
	if again.feedCAs()["studio"] == string(fake.CA.PEM) {
		t.Errorf("RESTART: the dispute is forgotten and attic checks studio against evil's CA again")
	}
	if again.Notes()["studio"].Disputed == nil {
		t.Error("the dispute isn't shown after a restart")
	}
}
