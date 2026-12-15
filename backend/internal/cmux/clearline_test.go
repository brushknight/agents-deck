package cmux

import (
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

type sendLog struct {
	AdapterClient
	sent []string
}

func (s *sendLog) SendText(_, text string) error { s.sent = append(s.sent, text); return nil }
func (s *sendLog) SendKey(_, key string) error   { s.sent = append(s.sent, key); return nil }

// cmux can't clear a line: ClearLine and Backspace are refused, and
// nothing of the call reaches the surface, its text neither.
func TestClearLineRefused(t *testing.T) {
	for _, k := range []terminal.Key{terminal.ClearLine, terminal.Backspace} {
		c := &sendLog{}
		err := (Adapter{Client: c}).Send(terminal.Handle{App: "cmux", ID: "S1"}, "x", terminal.Enter, k)
		if !errors.Is(err, terminal.ErrNoKey) || len(c.sent) != 0 {
			t.Errorf("%s: %v, sent %q", k, err, c.sent)
		}
	}
}
