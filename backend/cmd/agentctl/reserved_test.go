package main

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
)

// agentctl devices warns about a device saved under a name the deck keeps.
func TestReservedWarnings(t *testing.T) {
	got := reservedWarnings([]devices.Device{{Name: "desk-panel"}, {Name: "local"}, {Name: "phone"}})
	if len(got) != 1 || !strings.HasPrefix(got[0], `warning: "local" is a name kept for the deck itself`) {
		t.Fatalf("%q", got)
	}
}
