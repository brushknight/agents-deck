package orca

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"

// AdapterClient is what Adapter needs of Orca: Client, or a fake.
type AdapterClient interface {
	Read() (Snapshot, error)
	Screen(handle string) (string, error)
	Send(handle, text string, enter bool) error
	Switch(handle string) error
}

// Adapter is the terminal port's adapter for Orca. A handle's ID is Orca's
// terminal handle. Orca runs its agents: Kill refuses.
type Adapter struct{ Client AdapterClient }

var _ terminal.App = Adapter{}

// orcaKeys are the keys as the bytes a terminal sends for them: Orca's
// `terminal send` takes text only.
var orcaKeys = map[terminal.Key]string{
	terminal.Enter: "\r", terminal.Escape: "\x1b", terminal.Tab: "\t",
	terminal.Up: "\x1b[A", terminal.Down: "\x1b[B",
	terminal.ClearLine: "\x05\x15", terminal.Backspace: "\x7f", // Ctrl-E Ctrl-U; DEL
}

// Paste sends the text, bracketed when it has newlines.
func (t Adapter) Paste(h terminal.Handle, text string) error {
	if err := h.For("orca"); err != nil {
		return err
	}
	return t.Client.Send(h.ID, terminal.Bracketed(text), false)
}

// Send sends the text, then each key on its own.
func (t Adapter) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	if err := h.For("orca"); err != nil {
		return err
	}
	if text != "" {
		if err := t.Client.Send(h.ID, text, false); err != nil {
			return err
		}
	}
	for _, k := range keys {
		if err := t.Client.Send(h.ID, orcaKeys[k], false); err != nil {
			return err
		}
	}
	return nil
}

// Capture is the terminal's screen; Orca keeps no history to ask for.
func (t Adapter) Capture(h terminal.Handle, _ int) (string, error) {
	if err := h.For("orca"); err != nil {
		return "", err
	}
	return t.Client.Screen(h.ID)
}

// Kill refuses: Orca runs the agent.
func (Adapter) Kill(h terminal.Handle) error {
	if err := h.For("orca"); err != nil {
		return err
	}
	return terminal.ErrAppRuns
}

// List names Orca's terminals.
func (t Adapter) List() ([]terminal.Handle, error) {
	snap, err := t.Client.Read()
	var hs []terminal.Handle
	for _, tm := range snap.Terminals {
		hs = append(hs, terminal.Handle{App: "orca", ID: tm.Handle})
	}
	return hs, err
}

// Focus shows the terminal's tab in Orca. Bringing Orca forward (Front) is
// the caller's.
func (t Adapter) Focus(h terminal.Handle) error {
	if err := h.For("orca"); err != nil {
		return err
	}
	return t.Client.Switch(h.ID)
}
