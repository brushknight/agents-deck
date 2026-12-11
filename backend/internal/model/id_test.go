package model

import "testing"

func TestValidID(t *testing.T) {
	for _, ok := range []string{"k3f9a2", "a1", "k3f9a2@s", "k3f9a2@studio.local", "m7q2xd@attic-2"} {
		if !ValidID(ok) {
			t.Errorf("%q should be an id", ok)
		}
	}
	for _, bad := range []string{"", "K3F9A2", "k3 f9", "k3f9a2@", "@s", "k3f9a2@s@t", "../etc", "k3f9a2@s/x"} {
		if ValidID(bad) {
			t.Errorf("%q should not be an id", bad)
		}
	}
}
