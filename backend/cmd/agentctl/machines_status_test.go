package main

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/node"
)

func TestMachineStatusConnecting(t *testing.T) {
	now := time.Now()
	if s := machineStatus(node.State{Reachable: true, Connecting: true}, now); s != "connecting" {
		t.Errorf("connecting: %q", s)
	}
	if s := machineStatus(node.State{Reachable: true, RTTMs: 38}, now); s != "online · 38 ms" {
		t.Errorf("online: %q", s)
	}
}
