package sessionfiles

// P9 recheck proofs (package sessionfiles).

import (
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// Sweep removes every .handover-tmp-* folder, with no way to tell one
// left by a crash from one a running handover is filling. A second deck
// that starts on the same Claude account while a handover runs (a test
// deck keeps its own data folder but the account's projects folder is
// the real one) cuts that handover off.
func TestP9RecheckSweepRemovesAHandoverInFlight(t *testing.T) {
	dir := t.TempDir()
	sid := "0f6c1e2a-1111-2222-3333-444455556666"
	a, b := []byte("first part|"), []byte("second part")
	all := append(append([]byte{}, a...), b...)
	m := handover.Manifest{SessionID: sid, Files: []handover.File{{Path: "", Size: int64(len(all)), SHA256: p9sum(all)}}}
	swept := false
	path, err := Write(dir, "/work/shop", m, func(i int, off int64) ([]byte, error) {
		if off == 0 {
			return a, nil
		}
		if !swept {
			swept = true
			Sweep(dir) // another deck starting up now
		}
		return b, nil
	})
	if err != nil {
		t.Fatalf("a Sweep while the handover ran broke it: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("BUG: Write said the transcript is at %s, but a Sweep during the move took it: %v", path, err)
	}
}
