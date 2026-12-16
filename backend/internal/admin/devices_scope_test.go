package admin

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// The page's scope and revoke do what was asked, and no more.
func TestDeviceScopeAndRevoke(t *testing.T) {
	r := newRig(t)
	if err := r.a.Devices.AddNetwork("phone", devices.Act, "aa01", "sha256:AA:01"); err != nil {
		t.Fatal(err)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/devices/phone/scope", `{"scope":"view"}`); code != 204 {
		t.Fatalf("scope: %d", code)
	}
	if d, _ := r.a.Devices.Get("phone"); d.Scope != devices.View || d.Revoked {
		t.Fatalf("after scope view: %+v", d)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/devices/phone/scope", `{"scope":"root"}`); code != 400 {
		t.Fatalf("a scope that doesn't exist: %d", code)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/devices/phone/revoke", ""); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if d, _ := r.a.Devices.Get("phone"); !d.Revoked || d.Scope != devices.View {
		t.Fatalf("after revoke: %+v", d)
	}
}
