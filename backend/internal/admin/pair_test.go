package admin

import (
	"encoding/hex"
	"testing"
)

// A pairing code is 20 random hex characters.
func TestPairCode(t *testing.T) {
	r := newRig(t)
	r.a.PairInfo = func() (string, string) { return "https://deck.example:7341", "SHA256:test" }
	code, out := r.do(t, "POST", "/admin/v1/pair", `{"name": "desk-panel"}`)
	c, _ := out["code"].(string)
	if code != 200 || len(c) != 20 {
		t.Fatalf("%d %v: want a code of 20 characters", code, out)
	}
	if _, err := hex.DecodeString(c); err != nil {
		t.Errorf("code %q is not hex", c)
	}
}
