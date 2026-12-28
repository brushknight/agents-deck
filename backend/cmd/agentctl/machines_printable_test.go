package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
)

// Was the review's proof (#414): another machine's version, from its own
// hello, reached the terminal as sent. agentctl machines prints nothing
// with control characters now (the service cleans it too).
func TestMachinesPrintsNoEscapes(t *testing.T) {
	esc := "0.8.0\x1b]0;owned\x07\x1b[2J"
	r := machinesReply{Name: "studio", Version: "0.8.0", Fingerprint: "ab12cd",
		Machines: []local.MachineRow{{State: machines.State{Name: "attic", Reachable: true, Version: esc}, Address: "192.0.2.4:7341"}}}
	var b bytes.Buffer
	if err := printMachines(&b, r, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\x07") {
		t.Errorf("escape sequences reach the terminal: %q", b.String())
	}
	if !strings.Contains(b.String(), "attic") || !strings.Contains(b.String(), "\n") {
		t.Errorf("the list itself went: %q", b.String())
	}
}
