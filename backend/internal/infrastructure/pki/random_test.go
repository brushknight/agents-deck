package pki

import (
	"encoding/hex"
	"testing"
)

func TestRandomToken(t *testing.T) {
	a, b := RandomToken(), RandomToken()
	if len(a) != 64 {
		t.Fatalf("%d characters, want 64", len(a))
	}
	if _, err := hex.DecodeString(a); err != nil {
		t.Errorf("not hex: %v", err)
	}
	if a == b {
		t.Error("two tokens are the same")
	}
}
