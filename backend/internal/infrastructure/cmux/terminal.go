package cmux

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

// AdapterClient is what Adapter needs of cmux's socket: Client, or a fake.
type AdapterClient interface {
	Screen(surface string) (string, error)
	SendText(surface, text string) error
	SendKey(surface, key string) error
	Focus(surface string) error
}

// Adapter is the terminal port's adapter for cmux. A handle's ID is the
// surface (cmux's terminal). cmux runs its agents: Kill refuses.
type Adapter struct {
	Client   AdapterClient
	Sessions func() ([]Session, error) // for List; default: Sessions
	Denied   func(error)               // told of each ErrDenied (the deck logs the first)
}

var _ terminal.App = Adapter{}

// cmuxKeys are the keys as cmux's surface.send_key names them.
var cmuxKeys = map[terminal.Key]string{
	terminal.Enter: "enter", terminal.Escape: "escape", terminal.Tab: "tab",
	terminal.Up: "up", terminal.Down: "down",
}

func (t Adapter) check(err error) error {
	if errors.Is(err, ErrDenied) && t.Denied != nil {
		t.Denied(err)
	}
	return err
}

// Paste sends the text, bracketed when it has newlines.
func (t Adapter) Paste(h terminal.Handle, text string) error {
	if err := h.For("cmux"); err != nil {
		return err
	}
	return t.check(t.Client.SendText(h.ID, terminal.Bracketed(text)))
}

// Send sends the text, then each key on its own.
func (t Adapter) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	if err := h.For("cmux"); err != nil {
		return err
	}
	if err := noLineKeys(keys); err != nil {
		return err
	}
	if text != "" {
		if err := t.check(t.Client.SendText(h.ID, text)); err != nil {
			return err
		}
	}
	for _, k := range keys {
		if err := t.check(t.Client.SendKey(h.ID, cmuxKeys[k])); err != nil {
			return err
		}
	}
	return nil
}

// Capture is the terminal's visible screen; cmux's history isn't asked for.
func (t Adapter) Capture(h terminal.Handle, _ int) (string, error) {
	if err := h.For("cmux"); err != nil {
		return "", err
	}
	return t.Client.Screen(h.ID)
}

// Kill refuses: cmux runs the agent.
func (Adapter) Kill(h terminal.Handle) error {
	if err := h.For("cmux"); err != nil {
		return err
	}
	return terminal.ErrAppRuns
}

// List names the terminals with a live Claude session, from cmux's hooks.
func (t Adapter) List() ([]terminal.Handle, error) {
	sessions := t.Sessions
	if sessions == nil {
		sessions = Sessions
	}
	list, err := sessions()
	var hs []terminal.Handle
	for _, s := range list {
		hs = append(hs, terminal.Handle{App: "cmux", ID: s.Surface})
	}
	return hs, err
}

// Focus shows the terminal in its cmux window and brings cmux forward
// (Client.Focus).
func (t Adapter) Focus(h terminal.Handle) error {
	if err := h.For("cmux"); err != nil {
		return err
	}
	return t.check(t.Client.Focus(h.ID))
}

// noLineKeys refuses ClearLine and Backspace before anything is sent:
// cmux's names for Ctrl-E, Ctrl-U and Backspace aren't checked against the
// app, and a name it doesn't know could reach the agent as text.
func noLineKeys(keys []terminal.Key) error {
	for _, k := range keys {
		if k == terminal.ClearLine || k == terminal.Backspace {
			return terminal.ErrNoKey
		}
	}
	return nil
}
