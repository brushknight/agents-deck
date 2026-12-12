package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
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

// This machine keeps starting when its own name is kept for the deck, and
// says so in the log; a name that isn't a name at all stops the start.
func TestCheckMachineName(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
		log  string
	}{
		{"studio", true, ""},
		{"web", true, `this machine: "web" is a name kept for the deck itself: it still works, but pair or join it again under another name (machineName in config.json)`},
		{"Bad Name", false, ""},
	} {
		var logged []string
		err := checkMachineName(c.name, func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
		if (err == nil) != c.ok {
			t.Errorf("%q: %v", c.name, err)
		}
		if got := strings.Join(logged, "\n"); got != c.log {
			t.Errorf("%q logged %q, want %q", c.name, got, c.log)
		}
	}
}
