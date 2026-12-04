package daemon

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// Tools started here without hooks (Codex, Gemini, OpenCode) say nothing
// about their turns, and current Codex versions keep no session log for the
// deck to read. Their terminal does: while one works it redraws its status
// line ("Working (12s)") every second, and at its prompt it is quiet. So an
// agent like that is running while its terminal keeps changing and idle once
// the terminal has been quiet for quietAfter. When the tool exits, its tmux
// session ends with it and the agent shows exited, as for any agent.

// quietAfter is how long a hookless agent's terminal stays quiet before it
// shows idle instead of running.
var quietAfter = 30 * time.Second

// busyAfter is how many seconds in a row its terminal must change before an
// idle hookless agent shows running again: one keystroke, a resize or a
// prompt being pasted is not a turn.
const busyAfter = 3

// hookless: an agent started here whose tool has no hooks and no log the deck
// reads, so its terminal is all there is to go on.
func hookless(e *store.Entry) bool {
	return !e.External && !e.Sim && e.Transcript == "" && e.A.Tool != "claude" && e.A.Tool != "shell"
}

// outputRun follows one agent's terminal output: when it last changed and how
// many seconds in a row it has been changing.
type outputRun struct {
	last   time.Time
	streak int
}

// see takes the terminal's last output time (whole seconds, from tmux).
func (r *outputRun) see(out time.Time) {
	if !out.After(r.last) {
		return
	}
	if !r.last.IsZero() && out.Sub(r.last) <= 2*time.Second {
		r.streak++
	} else {
		r.streak = 1
	}
	r.last = out
}

// hooklessStatus moves a hookless agent between running and idle by its
// terminal output (r, already updated); it reports whether it changed.
func hooklessStatus(e *store.Entry, r *outputRun, now time.Time) bool {
	switch e.A.Status {
	case model.Running:
		since := r.last
		if e.A.StatusSince.After(since) {
			since = e.A.StatusSince
		}
		if now.Sub(since) > quietAfter {
			e.SetStatus(model.Idle)
			r.streak = 0
			return true
		}
	case model.Idle:
		busy := r.streak >= busyAfter && now.Sub(r.last) <= 2*time.Second &&
			r.last.After(e.A.StatusSince) && r.last.Sub(e.A.StartedAt) > startupOutput
		if busy {
			e.SetStatus(model.Running)
			return true
		}
	}
	return false
}
