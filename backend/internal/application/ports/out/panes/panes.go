// Package panes is the port for an agent's terminal as a live screen: what
// a stream to another machine's terminal (agentctl attach <id>@<tag>) reads
// and types into. The adapter is tmux.Panes, on the deck's own tmux server;
// tests use a fake.
package panes

import "errors"

// Screen is what an agent's terminal shows now: its lines, with their
// colours as escape sequences, its size and where the cursor is (0-based).
type Screen struct {
	Lines            []string
	Cols, Rows       int
	CursorX, CursorY int
}

// Equal says whether two screens show the same.
func (s Screen) Equal(o Screen) bool {
	if s.Cols != o.Cols || s.Rows != o.Rows || s.CursorX != o.CursorX || s.CursorY != o.CursorY || len(s.Lines) != len(o.Lines) {
		return false
	}
	for i := range s.Lines {
		if s.Lines[i] != o.Lines[i] {
			return false
		}
	}
	return true
}

// ErrGone: the agent's terminal is gone (the agent ended).
var ErrGone = errors.New("the agent's terminal is gone")

// Panes are the terminals of this machine's own agents, by agent id.
type Panes interface {
	// Screen is the agent's screen now, or ErrGone.
	Screen(agent string) (Screen, error)
	// Type sends bytes to the agent's terminal as typed keys.
	Type(agent string, keys []byte) error
	// Resize makes the agent's window cols by rows; 0 by 0 gives it back
	// to tmux's own sizing.
	Resize(agent string, cols, rows int) error
	// GiveBack gives every window of the deck's own agents back to tmux's
	// own sizing: a stream cut short by a restart may have left one at a
	// viewer's size. Other windows are left alone.
	GiveBack() error
}
