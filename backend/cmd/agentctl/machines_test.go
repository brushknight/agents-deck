package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// Decks seen on the LAN are listed under the machines, as decks to invite:
// name, the start of the CA fingerprint (as a join code carries it), where.
func TestPrintSeen(t *testing.T) {
	var b bytes.Buffer
	printSeen(&b, nil)
	if b.Len() != 0 {
		t.Fatalf("printed %q with nothing seen", b.String())
	}
	printSeen(&b, []node.SeenDeck{{Name: "renderer", CA: "sha256:3D:1F:9A:0C:55:E2:B7:A1:00:11", Addresses: []string{"192.0.2.7:7341"}, At: time.Now()}})
	out := b.String()
	for _, want := range []string{"seen on this network, not in this workspace", "renderer", "3D1F9A0C55E2B7A1", "192.0.2.7:7341"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// agentctl machines: this machine's CA first, then each machine with its
// agents and version, a version unlike this machine's marked.
func TestPrintMachines(t *testing.T) {
	r := machinesReply{Name: "studio", Version: "0.8.0", Fingerprint: "ab12cd",
		Machines: []local.MachineRow{
			{State: machines.State{Name: "attic", Reachable: true, Version: "0.8.0"}, Address: "192.0.2.4:7341"},
			{State: machines.State{Name: "loft", Reachable: true, Version: "0.7.2"}, Address: "192.0.2.5:7341"},
		}}
	agents := agentsPerMachine([]model.Agent{{ID: "a1"}, {ID: "a2"}, {ID: "a3", Machine: "attic"}}, "studio")
	var b bytes.Buffer
	if err := printMachines(&b, r, agents, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		"studio · 0.8.0 · CA ab12cd\n",
		"NAME     STATUS",
		"AGENTS   VERSION",
		"studio   this machine    2        0.8.0",
		"attic    ",
		"1        0.8.0",
		"0.7.2 *",
		"* not this machine's version",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "0.8.0 *") {
		t.Errorf("the same version marked:\n%s", got)
	}
}
