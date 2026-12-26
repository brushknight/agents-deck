package tmux

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
)

// Panes are the deck's agents' terminals as live screens (panes.Panes):
// agent id → session a-<id> on the deck's own tmux server.
type Panes struct{}

// paneInfo is what Screen asks tmux first: the pane's size and cursor.
const paneInfo = "#{pane_width} #{pane_height} #{cursor_x} #{cursor_y}"

// Screen reads the pane's size and cursor and its visible lines with their
// colours (capture-pane -e), in one call to tmux.
func (Panes) Screen(agent string) (panes.Screen, error) {
	t := ExactPane("a-" + agent)
	out, err := run("display-message", "-p", "-t", t, paneInfo, ";", "capture-pane", "-p", "-e", "-t", t)
	if err != nil {
		return panes.Screen{}, paneErr(err)
	}
	return parseScreen(out)
}

// parseScreen reads Screen's output: the info line, then the lines.
func parseScreen(out string) (panes.Screen, error) {
	head, body, _ := strings.Cut(out, "\n")
	f := strings.Fields(head)
	if len(f) != 4 {
		return panes.Screen{}, errors.New("tmux said no pane size")
	}
	var n [4]int
	for i, v := range f {
		x, err := strconv.Atoi(v)
		if err != nil {
			return panes.Screen{}, errors.New("tmux said no pane size")
		}
		n[i] = x
	}
	s := panes.Screen{Cols: n[0], Rows: n[1], CursorX: n[2], CursorY: n[3], Lines: strings.Split(body, "\n")}
	if len(s.Lines) > s.Rows && s.Rows > 0 {
		s.Lines = s.Lines[:s.Rows]
	}
	return s, nil
}

// Type sends the bytes as keys, each as its own hex key (send-keys -H), so
// control keys and escape sequences reach the agent as they were typed.
func (Panes) Type(agent string, keys []byte) error {
	if len(keys) == 0 {
		return nil
	}
	args := []string{"send-keys", "-t", ExactPane("a-" + agent), "-H"}
	for _, b := range keys {
		args = append(args, strconv.FormatUint(uint64(b), 16))
	}
	_, err := run(args...)
	return paneErr(err)
}

// Resize makes the agent's window cols by rows, as a tmux client of that
// size would. 0 by 0 gives the window back to tmux's own sizing (the
// window-size option unset), as when the viewer leaves.
func (Panes) Resize(agent string, cols, rows int) error {
	w := Exact("a-" + agent)
	if cols <= 0 || rows <= 0 {
		// resize-window sets window-size to manual: unset it after.
		_, err := run("resize-window", "-A", "-t", w, ";", "set-option", "-w", "-u", "-t", ExactPane("a-"+agent), "window-size")
		return paneErr(err)
	}
	_, err := run("resize-window", "-t", w, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows))
	return paneErr(err)
}

// GiveBack gives the window of every agent session (a-<id>) back to tmux's
// own sizing. Sessions with other names are not the deck's: left alone.
func (p Panes) GiveBack() error {
	live, running, err := List()
	if err != nil || !running {
		return err
	}
	var first error
	for _, id := range agentSessions(live) {
		if err := p.Resize(id, 0, 0); err != nil && first == nil && !errors.Is(err, panes.ErrGone) {
			first = err
		}
	}
	return first
}

// agentSessions are the agent ids of the deck's own sessions among names.
func agentSessions(names map[string]bool) []string {
	var ids []string
	for name := range names {
		if id, ok := strings.CutPrefix(name, "a-"); ok && id != "" && !strings.ContainsAny(id, ".:= ") {
			ids = append(ids, id)
		}
	}
	return ids
}

// paneErr is panes.ErrGone when tmux has no such session (or no server).
func paneErr(err error) error {
	if err == nil {
		return nil
	}
	if noServer(err) {
		return panes.ErrGone
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		msg := string(ee.Stderr)
		if strings.Contains(msg, "can't find session") || strings.Contains(msg, "can't find pane") || strings.Contains(msg, "can't find window") {
			return panes.ErrGone
		}
	}
	return describe(err)
}
