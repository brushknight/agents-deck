// Package terminal is the port for the terminals agents run in: the deck's
// own tmux server, and the apps that run agents themselves (Orca, herdr,
// cmux). It is what the deck asks of them: type a prompt, press keys, read
// the screen, stop the agent, list what runs there, and for an app, show the
// agent in it.
//
// The adapters are tmux.Adapter, orca.Adapter, herdr.Adapter and
// cmux.Adapter; memory.Terminal is one for tests. The suite in
// terminaltest checks each of them against the same contract.
package terminal

import (
	"errors"
	"strings"
)

// Handle names an agent's terminal. It is read from the agent's record.
type Handle struct {
	App    string // "" for the deck's own tmux server; "orca", "herdr", "cmux"
	ID     string // the tmux session, Orca's terminal handle, herdr's pane, cmux's surface
	Socket string // herdr: the socket of the herdr session the pane is in
}

// Key is a key to press, by name.
type Key string

// The keys the deck presses.
const (
	Enter  Key = "Enter"
	Escape Key = "Escape"
	Tab    Key = "Tab"
	Up     Key = "Up"
	Down   Key = "Down"
	// ClearLine empties the line the cursor is on, in an agent's input box
	// or a shell: to the line's end, then everything before it (Ctrl-E,
	// Ctrl-U). Nothing else changes, so it is safe on an empty line.
	ClearLine Key = "ClearLine"
	// Backspace deletes the character before the cursor; at the start of a
	// line, it joins the line to the one above.
	Backspace Key = "Backspace"
)

// ErrNoKey: this terminal can't press that key. The deck goes on without it.
var ErrNoKey = errors.New("this terminal can't press that key")

// Terminal is a place agents run in.
type Terminal interface {
	// Paste types text as one paste: newlines in it are part of the text,
	// they don't submit it. It doesn't press Enter.
	Paste(h Handle, text string) error
	// Send types text as it is, then presses keys, in that order.
	Send(h Handle, text string, keys ...Key) error
	// Capture is the screen as text, with back lines of history above it
	// where the terminal keeps them.
	Capture(h Handle, back int) (string, error)
	// Kill stops the agent. ErrAppRuns where an app runs it.
	Kill(h Handle) error
	// List names the agents running there now.
	List() ([]Handle, error)
}

// App is a terminal app that shows its agents itself.
type App interface {
	Terminal
	// Focus shows the agent in the app and brings the app forward.
	Focus(h Handle) error
}

// ErrOtherApp: the handle names a terminal of another app. Each adapter
// refuses it, so a handle never reaches the wrong terminal.
var ErrOtherApp = errors.New("this handle is for another terminal")

// For is nil when the handle is for app ("" for the deck's own tmux
// server), else ErrOtherApp.
func (h Handle) For(app string) error {
	if h.App != app {
		return ErrOtherApp
	}
	return nil
}

// ErrAppRuns: the deck doesn't stop an agent that an app runs. Dismissing
// it only takes it off the deck.
var ErrAppRuns = errors.New("an app runs this agent: stop it there")

// Bracketed wraps multi-line text in a bracketed paste, so an app that takes
// raw text sees its newlines as part of it rather than as Enter.
func Bracketed(text string) string {
	if !strings.Contains(text, "\n") {
		return text
	}
	return "\x1b[200~" + text + "\x1b[201~"
}
