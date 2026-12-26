package tmux

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"

// Adapter is the terminal port's adapter for the deck's own tmux server
// (Socket). A handle's ID is the session's name.
type Adapter struct{}

var _ terminal.Terminal = Adapter{}

// Paste types text as one paste (Paste).
func (Adapter) Paste(h terminal.Handle, text string) error {
	if err := h.For(""); err != nil {
		return err
	}
	return Paste(h.ID, text)
}

// Send types text, then presses keys (SendKeys). tmux names keys as the
// port does, but for ClearLine (C-e C-u) and Backspace (BSpace).
func (Adapter) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	if err := h.For(""); err != nil {
		return err
	}
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		switch k {
		case terminal.ClearLine:
			names = append(names, "C-e", "C-u")
		case terminal.Backspace:
			names = append(names, "BSpace")
		default:
			names = append(names, string(k))
		}
	}
	return SendKeys(h.ID, text, names...)
}

// Capture is the pane's text with back lines of history. A session that's
// gone gives "".
func (Adapter) Capture(h terminal.Handle, back int) (string, error) {
	if err := h.For(""); err != nil {
		return "", err
	}
	return Capture(h.ID, back), nil
}

// Kill ends the session and the agent in it.
func (Adapter) Kill(h terminal.Handle) error {
	if err := h.For(""); err != nil {
		return err
	}
	return Kill(h.ID)
}

// List names the sessions on the server; none when it isn't running.
func (Adapter) List() ([]terminal.Handle, error) {
	var hs []terminal.Handle
	for name := range Sessions() {
		hs = append(hs, terminal.Handle{ID: name})
	}
	return hs, nil
}
