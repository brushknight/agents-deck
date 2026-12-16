//go:build !windows

package orca

import (
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
)

// TestMain lets this test binary play Orca's CLI (terminaltest.StartOrcaCLI).
func TestMain(m *testing.M) {
	if code, ok := terminaltest.RunOrcaCLI(os.Args[1:]); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// The terminal contract on Orca, answered from its recording. Focus shows
// the agent's tab; bringing Orca forward (Front) is the deck's, after it.
func TestTerminalContract(t *testing.T) {
	r := terminaltest.Load(t, "orca")
	cli, bin := terminaltest.StartOrcaCLI(t)
	terminaltest.Run(t, terminaltest.Case{
		Term:   Adapter{Client: Client{Bin: bin}},
		Handle: terminal.Handle{App: "orca", ID: r.Handle},
		Sent:   cli.Sent,
		Want:   r.Want(),
		Screen: r.Screen,
		Gone:   cli.Gone,
	})
}
