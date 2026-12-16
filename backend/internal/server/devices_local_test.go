package server

import (
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// The unix socket's device commands do what they say and leave one audit line each.
func TestLocalDeviceActionsAreAudited(t *testing.T) {
	s, _ := newTestServer()
	h := s.UnixHandler(nil)
	if c := do(h, "POST", "/local/devices/viewer/scope", `{"scope":"act"}`, nil).Code; c != 204 {
		t.Fatalf("scope: %d", c)
	}
	if c := do(h, "POST", "/local/devices/panel/revoke", "", nil).Code; c != 204 {
		t.Fatalf("revoke: %d", c)
	}
	if d, _ := s.Devices.Get("viewer"); d.Scope != devices.Act {
		t.Errorf("viewer: scope %s", d.Scope)
	}
	if d, _ := s.Devices.Get("panel"); !d.Revoked {
		t.Error("panel was not revoked")
	}
	if c := do(h, "POST", "/local/devices/nobody/revoke", "", nil).Code; c != 404 {
		t.Errorf("unknown device: %d", c)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	for _, want := range []string{`"device":"local","action":"scope viewer","status":204`, `"device":"local","action":"revoke panel","status":204`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no audit line %s in:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "nobody") {
		t.Errorf("a refused action was audited:\n%s", b)
	}
}
