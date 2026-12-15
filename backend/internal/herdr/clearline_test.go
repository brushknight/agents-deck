package herdr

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
func (s *sendLog) SendKeys(_ string, keys ...string) error {
	s.sent = append(s.sent, keys...)
	return nil
}

// herdr can't clear a line: ClearLine and Backspace are refused, and
// nothing of the call reaches the pane, its text neither.
func TestClearLineRefused(t *testing.T) {
	for _, k := range []terminal.Key{terminal.ClearLine, terminal.Backspace} {
		c := &sendLog{}
		a := Adapter{Dial: func(string) AdapterClient { return c }}
		err := a.Send(terminal.Handle{App: "herdr", ID: "w1:p1"}, "x", terminal.Enter, k)
		if !errors.Is(err, terminal.ErrNoKey) || len(c.sent) != 0 {
			t.Errorf("%s: %v, sent %q", k, err, c.sent)
		}
	}
}
