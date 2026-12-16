package main

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// agentctl devices prints the table, then a warning for each device saved
// under a name the deck keeps for itself.
func TestDevicesListWarnsReservedNames(t *testing.T) {
	var out strings.Builder
	list := []devices.Device{{Name: "desk-panel", Kind: devices.Network}, {Name: "local", Kind: devices.Network}, {Name: "phone", Kind: devices.Network}}
	if err := printDevices(&out, list, nil, nil); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "NAME") {
		t.Fatalf("output:\n%s", out.String())
	}
	if want := `warning: "local" is a name kept for the deck itself: it still works, but pair or join it again under another name`; lines[4] != want {
		t.Errorf("last line %q, want %q", lines[4], want)
	}
	if got := reservedWarnings(list); len(got) != 1 {
		t.Errorf("warnings %q", got)
	}
}
