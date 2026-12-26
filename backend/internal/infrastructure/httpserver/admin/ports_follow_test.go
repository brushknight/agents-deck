package admin

import "testing"

func TestRegisterKeepsTheUSBIdentity(t *testing.T) {
	r := newRig(t)
	code, _ := r.do(t, "POST", "/admin/v1/ports/"+portID(newPort)+"/register", `{}`)
	if code != 200 {
		t.Fatalf("register: %d", code)
	}
	for _, p := range r.a.registeredPorts() {
		if p.Path == newPort && p.USB != "" {
			t.Errorf("a port with no serial number got an identity: %+v", p)
		}
	}
}
