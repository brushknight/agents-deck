package orca

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

type sendLog struct {
	AdapterClient
	sent []string
}

func (s *sendLog) Send(_, text string, _ bool) error { s.sent = append(s.sent, text); return nil }

// Orca's `terminal send` takes text: ClearLine and Backspace go as the
// bytes the keys send.
func TestClearLineBytes(t *testing.T) {
	c := &sendLog{}
	if err := (Adapter{Client: c}).Send(terminal.Handle{App: "orca", ID: "t1"}, "", terminal.ClearLine, terminal.Backspace); err != nil {
		t.Fatal(err)
	}
	if len(c.sent) != 2 || c.sent[0] != "\x05\x15" || c.sent[1] != "\x7f" {
		t.Errorf("%q", c.sent)
	}
}
