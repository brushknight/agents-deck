package node

import (
	"errors"
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// A manager with no data folder keeps no call: it never writes an outbox
// in the working folder.
func TestEnqueueNeedsADataFolder(t *testing.T) {
	m, other := testManager(t, "studio"), testManager(t, "attic")
	linkAs(t, m, other, access.Admin)
	if m.Dir != "" {
		t.Fatal("testManager sets Dir now: give this test one without")
	}
	if _, err := m.Enqueue("attic", "local", "POST", "/v1/agents/k3f9a2/prompt", nil); err == nil {
		t.Error("a call was kept with no data folder")
	}
	if _, err := os.Stat("outbox"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an outbox in the working folder: %v", err)
	}
}
