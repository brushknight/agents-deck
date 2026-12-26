package server

import (
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"testing"
)

// RandomToken makes the deck's secrets and pairing codes (pki.RandomToken).
func TestRandomToken(t *testing.T) {
	if a, b := pki.RandomToken(), pki.RandomToken(); len(a) != 64 || a == b {
		t.Errorf("%q, %q: want two different tokens of 64 characters", a, b)
	}
}
