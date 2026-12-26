package devices

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// A pairing code stops working after PairingCodeTTL, and is spent by the try.
func TestPairingCodeExpires(t *testing.T) {
	r := &Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	if err := r.NewPairingCode("tablet", access.View, "c1"); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	p := r.codes["c1"]
	if left := time.Until(p.expires); left > PairingCodeTTL || left < PairingCodeTTL-time.Second {
		t.Errorf("a new code is good for %v, want %v", left, PairingCodeTTL)
	}
	p.expires = time.Now().Add(-time.Second)
	r.codes["c1"] = p
	r.mu.Unlock()
	same := func(a, b string) bool { return a == b }
	if _, _, ok := r.RedeemPairingCode("c1", same); ok {
		t.Fatal("an expired code paired")
	}
	if _, _, ok := r.RedeemPairingCode("c1", same); ok {
		t.Fatal("an expired code was kept")
	}
}
