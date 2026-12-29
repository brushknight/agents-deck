package sessionfiles

import (
	"os"
	"testing"
)

// Sweep removes every .handover-tmp-* folder, with no way to tell one
// left by a crash from one a running handover is filling. A second deck
// that starts on the same Claude account while a handover runs (a test
// deck keeps its own data folder but the account's projects folder is
// the real one) cuts that handover off.
func TestSweepRemovesAHandoverInFlight(t *testing.T) {
	dir := t.TempDir()
	sid := "0f6c1e2a-1111-2222-3333-444455556666"
	m, whole := oneFile(t, sid, []byte("first part|second part"), "")
	swept := false
	path, err := Write(dir, "/work/shop", m, func(off int64) ([]byte, error) {
		b, err := whole(off)
		if off == 0 {
			return b[:len(b)/2], err // the archive in two parts
		}
		if !swept {
			swept = true
			Sweep(dir) // another deck starting up now
		}
		return b, err
	})
	if err != nil {
		t.Fatalf("a Sweep while the handover ran broke it: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("BUG: Write said the transcript is at %s, but a Sweep during the move took it: %v", path, err)
	}
}
