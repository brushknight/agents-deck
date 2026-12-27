package node

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// A member can't take over a name this machine isn't linked with: evil,
// an admin member linked with attic, introduces "studio" with a CA it
// holds, after garage introduced the real studio. Attic keeps the first
// record, answers 409, skips the same record in a list sent over, and
// audits the conflict once per ConflictAuditEvery.
func TestMemberNameNotTakenOver(t *testing.T) {
	dir := t.TempDir()
	mgr := func(name string) *Manager {
		d := filepath.Join(dir, name)
		return &Manager{Name: name, CA: testCA(t, d, name), Path: filepath.Join(d, "machines.json")}
	}
	attic, garage, evil := mgr("attic"), mgr("garage"), mgr("evil")
	studio := testCA(t, filepath.Join(dir, "studio"), "studio")
	fake := testCA(t, filepath.Join(dir, "fake"), "studio") // evil's, in studio's name
	attic.Devices = &devices.Registry{Path: filepath.Join(dir, "attic", "devices.json"), Files: filestore.JSON{}}
	attic.Audit = &devices.Audit{Path: filepath.Join(dir, "attic", "audit.log")}
	now := time.Now()
	attic.SetClock(func() time.Time { return now })
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	real, err := garage.record("studio", string(studio.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(real); !ok || err != nil {
		t.Fatalf("garage's record of studio: %v %v", ok, err)
	}

	time.Sleep(5 * time.Millisecond) // later than garage's record
	forged, err := evil.record("studio", string(fake.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: forged})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	if code != http.StatusConflict {
		t.Fatalf("evil introducing studio with another CA: %d %v, want 409", code, out)
	}
	if _, err := attic.takeMember(forged); !errors.Is(err, workspace.ErrOtherCA) {
		t.Fatalf("the same record in a list sent over: %v", err)
	}
	// Even studio's own record can't change its CA.
	self, err := (&Manager{Name: "studio", CA: fake}).record("studio", string(fake.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attic.takeMember(self); err == nil {
		t.Fatal("a record signed by the new CA itself was taken")
	}
	for _, r := range attic.Members() {
		if r.Name == "studio" && r.CAFingerprint != studio.Fingerprint() {
			t.Fatalf("studio's CA was replaced: %v", r)
		}
	}
	conflicts := func() int {
		b, _ := os.ReadFile(attic.Audit.Path)
		return strings.Count(string(b), `"member-conflict"`)
	}
	if n := conflicts(); n != 1 {
		t.Fatalf("member-conflict lines: %d, want 1", n)
	}
	now = now.Add(ConflictAuditEvery)
	_, _ = attic.takeMember(forged)
	if n := conflicts(); n != 2 {
		t.Errorf("after the wait: %d lines, want 2", n)
	}

	// A brand-new name is still taken from any admin member.
	other := testCA(t, filepath.Join(dir, "shed"), "shed")
	r, err := evil.record("shed", string(other.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(introduction{Member: r})
	if code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body); code != http.StatusOK {
		t.Errorf("a new name: %d %v", code, out)
	}
}
