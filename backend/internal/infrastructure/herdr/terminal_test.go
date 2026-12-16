//go:build !windows

package herdr

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
)

// The terminal contract on herdr, answered from its recording.
func TestTerminalContract(t *testing.T) {
	r := terminaltest.Load(t, "herdr")
	f, sock := terminaltest.Serve(t, r, `{"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`)
	t.Setenv("HERDR_SOCKET_PATH", sock)
	a := Adapter{Sockets: func() []string { return []string{sock} }}
	terminaltest.Run(t, terminaltest.Case{
		Term:   a,
		Handle: terminal.Handle{App: "herdr", ID: r.Handle, Socket: sock},
		Sent:   f.Sent,
		Want:   r.Want(),
		Screen: r.Screen,
		Gone:   f.Gone,
	})
}
