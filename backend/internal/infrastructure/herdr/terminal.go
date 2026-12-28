package herdr

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"

// AdapterClient is what Adapter needs of one herdr session: Client, or a fake.
type AdapterClient interface {
	Read() (Snapshot, error)
	Screen(pane string) (string, error)
	SendText(pane, text string) error
	SendKeys(pane string, keys ...string) error
	Focus(pane string) error
}

// Adapter is the terminal port's adapter for herdr. A handle's ID is the
// pane, its Socket the herdr session's socket, or a herdr machine
// (MachineSocket), reached through the herdr CLI. herdr runs its agents:
// Kill refuses.
type Adapter struct {
	Dial    func(socket string) AdapterClient // default: a Client on the socket
	Sockets func() []string                   // for List; default: Sockets
}

var _ terminal.App = Adapter{}

// herdrKeys are the keys as herdr's pane.send_keys names them.
var herdrKeys = map[terminal.Key]string{
	terminal.Enter: "enter", terminal.Escape: "esc", terminal.Tab: "tab",
	terminal.Up: "up", terminal.Down: "down",
}

func (t Adapter) client(socket string) AdapterClient {
	if t.Dial != nil {
		return t.Dial(socket)
	}
	if id, ok := MachineOf(socket); ok {
		return CLIClient{Bin: Bin(), Machine: id}
	}
	return Client{Socket: socket}
}

// Paste sends the text, bracketed when it has newlines.
func (t Adapter) Paste(h terminal.Handle, text string) error {
	if err := h.For("herdr"); err != nil {
		return err
	}
	return t.client(h.Socket).SendText(h.ID, terminal.Bracketed(text))
}

// Send sends the text, then the keys in one call.
func (t Adapter) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	if err := h.For("herdr"); err != nil {
		return err
	}
	if err := noLineKeys(keys); err != nil {
		return err
	}
	c := t.client(h.Socket)
	if text != "" {
		if err := c.SendText(h.ID, text); err != nil {
			return err
		}
	}
	if len(keys) == 0 {
		return nil
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = herdrKeys[k]
	}
	return c.SendKeys(h.ID, names...)
}

// Capture is the pane's visible screen; herdr's history isn't asked for.
func (t Adapter) Capture(h terminal.Handle, _ int) (string, error) {
	if err := h.For("herdr"); err != nil {
		return "", err
	}
	return t.client(h.Socket).Screen(h.ID)
}

// Kill refuses: herdr runs the agent.
func (Adapter) Kill(h terminal.Handle) error {
	if err := h.For("herdr"); err != nil {
		return err
	}
	return terminal.ErrAppRuns
}

// List names the panes with an agent, in every herdr session that answers.
// The first session that fails gives the error, after the rest are read.
func (t Adapter) List() ([]terminal.Handle, error) {
	sockets := t.Sockets
	if sockets == nil {
		sockets = Sockets
	}
	var hs []terminal.Handle
	var first error
	for _, s := range sockets() {
		snap, err := t.client(s).Read()
		if err != nil && first == nil {
			first = err
		}
		for _, a := range snap.Agents {
			hs = append(hs, terminal.Handle{App: "herdr", ID: a.PaneID, Socket: s})
		}
	}
	return hs, first
}

// Focus shows the agent's pane in herdr. Bringing up the terminal herdr
// runs in is the caller's.
func (t Adapter) Focus(h terminal.Handle) error {
	if err := h.For("herdr"); err != nil {
		return err
	}
	return t.client(h.Socket).Focus(h.ID)
}

// noLineKeys refuses ClearLine and Backspace before anything is sent:
// herdr's names for Ctrl-E, Ctrl-U and Backspace aren't checked against the
// app, and a name it doesn't know could reach the agent as text.
func noLineKeys(keys []terminal.Key) error {
	for _, k := range keys {
		if k == terminal.ClearLine || k == terminal.Backspace {
			return terminal.ErrNoKey
		}
	}
	return nil
}
