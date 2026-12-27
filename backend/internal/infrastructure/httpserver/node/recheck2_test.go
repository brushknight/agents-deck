package node

// Recheck 2 proofs (P4 #355 at 9e7d7b71), the comeback adapted to the
// decision that keeps it but makes it loud.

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

func rc2Setup(t *testing.T) (attic, garage, evil *Manager, studioFP string, fakePEM string, dir string) {
	dir = t.TempDir()
	mgr := func(name string) *Manager {
		d := filepath.Join(dir, name)
		return &Manager{Name: name, CA: testCA(t, d, name), Path: filepath.Join(d, "machines.json")}
	}
	attic, garage, evil = mgr("attic"), mgr("garage"), mgr("evil")
	studio := testCA(t, filepath.Join(dir, "studio"), "studio")
	fake := testCA(t, filepath.Join(dir, "fake"), "studio")
	attic.Devices = &devices.Registry{Path: filepath.Join(dir, "attic", "devices.json"), Files: filestore.JSON{}}
	attic.Audit = &devices.Audit{Path: filepath.Join(dir, "attic", "audit.log")}
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
		if err := attic.Devices.AddNode(x.Name, access.Admin, "0"+x.Name, x.CA.Fingerprint(), x.CA.Fingerprint()); err != nil {
			t.Fatal(err)
		}
	}
	real, err := garage.record("studio", string(studio.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(real); !ok || err != nil {
		t.Fatalf("setup: %v %v", ok, err)
	}
	return attic, garage, evil, studio.Fingerprint(), string(fake.PEM), dir
}

// A live (not removed) studio can't be pushed with Fresh set either.
func TestRC2FreshDoesNotPushALiveName(t *testing.T) {
	attic, _, evil, _, fakePEM, _ := rc2Setup(t)
	time.Sleep(5 * time.Millisecond)
	r, err := evil.record("studio", fakePEM, nil, true) // claims a fresh join
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: r})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	if code != http.StatusConflict {
		t.Errorf("a fresh record for a live name: %d %v, want 409", code, out)
	}
	if _, err := attic.takeMember(r); !errors.Is(err, workspace.ErrOtherCA) {
		t.Errorf("in a list: %v", err)
	}
}

// Evil (any admin member) removes studio, then introduces "studio" with
// its own CA, Fresh set in its own signed record: no join code is
// redeemed anywhere, yet attic takes the record and issues a token for
// "studio" with evil's CA.
func TestRC2RemoveThenReintroduceWithoutACode(t *testing.T) {
	attic, _, evil, studioFP, fakePEM, _ := rc2Setup(t)
	rm, err := evil.removal("studio", studioFP)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(rm); !ok || err != nil {
		t.Fatalf("evil's removal of studio: %v %v", ok, err)
	}
	time.Sleep(5 * time.Millisecond)
	r, err := evil.record("studio", fakePEM, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: r})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	t.Logf("reintroduce: %d %v", code, out)
	// Decision: the path stays (a machine set up again with a new CA comes
	// back so), but loudly: audited, naming the introducer, and noted in
	// the machines list.
	listed := false
	for _, m := range attic.Members() {
		if m.Name == "studio" && m.CA == fakePEM {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("studio didn't come back (code %d)", code)
	}
	n := attic.Notes()["studio"]
	if len(n.Returned) != 1 || n.Returned[0].By != "evil" || n.Returned[0].WasCA != studioFP {
		t.Errorf("COMEBACK not noted for the machines list: %+v", n.Returned)
	}
	b, _ := os.ReadFile(attic.Audit.Path)
	if !strings.Contains(string(b), `"member-returned-other-ca"`) || !strings.Contains(string(b), "introduced by evil") {
		t.Errorf("COMEBACK not audited: %s", b)
	}
	// Kept in members.json: a restart still shows it.
	again := &Manager{Name: "attic", CA: attic.CA, Path: attic.Path}
	if len(again.Notes()["studio"].Returned) == 0 {
		t.Error("the note is lost on restart")
	}
}
