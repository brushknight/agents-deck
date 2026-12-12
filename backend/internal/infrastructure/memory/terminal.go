package memory

import (
	"fmt"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

// Terminal is a terminal in memory: a test starts agents in it with a
// screen, and reads back what reached each one, as a terminal would show it
// to the agent (a paste bracketed, keys by name). Safe for concurrent use.
type Terminal struct {
	mu      sync.Mutex
	screens map[string]string   // agent ID -> its screen
	got     map[string][]string // agent ID -> what reached it
	focused []string
}

var _ terminal.App = (*Terminal)(nil)

// Start runs an agent with this screen.
func (t *Terminal) Start(id, screen string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.screens == nil {
		t.screens, t.got = map[string]string{}, map[string][]string{}
	}
	t.screens[id] = screen
}

// Got is what reached the agent since the last call: a paste as
// "\x1b[200~text\x1b[201~", text as it is, keys as "<Enter>".
func (t *Terminal) Got(id string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.Join(t.got[id], "")
	delete(t.got, id)
	return s
}

// Focused are the agents Focus showed, in order.
func (t *Terminal) Focused() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.focused...)
}

func (t *Terminal) put(h terminal.Handle, s ...string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.screens[h.ID]; !ok {
		return fmt.Errorf("no agent %q", h.ID)
	}
	t.got[h.ID] = append(t.got[h.ID], s...)
	return nil
}

// Paste types text as one bracketed paste.
func (t *Terminal) Paste(h terminal.Handle, text string) error {
	return t.put(h, "\x1b[200~"+text+"\x1b[201~")
}

// Send types text, then presses keys.
func (t *Terminal) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	s := []string{text}
	for _, k := range keys {
		s = append(s, "<"+string(k)+">")
	}
	return t.put(h, s...)
}

// Capture is the agent's screen; there is no history.
func (t *Terminal) Capture(h terminal.Handle, _ int) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.screens[h.ID]
	if !ok {
		return "", fmt.Errorf("no agent %q", h.ID)
	}
	return s, nil
}

// Kill stops the agent.
func (t *Terminal) Kill(h terminal.Handle) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.screens[h.ID]; !ok {
		return fmt.Errorf("no agent %q", h.ID)
	}
	delete(t.screens, h.ID)
	return nil
}

// List names the running agents.
func (t *Terminal) List() ([]terminal.Handle, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var hs []terminal.Handle
	for id := range t.screens {
		hs = append(hs, terminal.Handle{ID: id})
	}
	return hs, nil
}

// Focus shows the agent.
func (t *Terminal) Focus(h terminal.Handle) error {
	if err := t.put(h); err != nil {
		return err
	}
	t.mu.Lock()
	t.focused = append(t.focused, h.ID)
	t.mu.Unlock()
	return nil
}
