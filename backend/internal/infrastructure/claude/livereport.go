package claude

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// LiveReport is what the deck read of a hand-started session it watches:
// Claude Code's own report (Live), what its transcript gained (Tail), its
// subagents, and whether its main thread is in a turn and in which tool.
// It is read without the store's lock and applied under it.
type LiveReport struct {
	Live      Live
	Tail      sessions.Report // nil: nothing read
	Subagents []model.Subagent
	Turn      bool
	Tool      string
}

var _ sessions.Report = LiveReport{}

// Apply folds the report into the session's agent.
func (r LiveReport) Apply(e *sessions.Entry) bool {
	changed := r.Tail != nil && r.Tail.Apply(e) // tokens, context, model, title
	e.LiveTTY, e.LiveAttach = r.Live.TTY, r.Live.ShortID
	changed = PutSubagents(e, r.Subagents) || changed
	changed = LiveStatus(e, r.Live, r.Turn, r.Tool) || changed
	return FollowSubagents(e) || changed
}

// LiveStatus reads a watched session's state: Claude Code's own report when
// it has one, else the end of its transcript (turn, and the tool it is in).
// Working until Claude's final reply of the turn, then idle (hungry once a
// turn finishes while the deck watches).
func LiveStatus(e *sessions.Entry, l Live, turn bool, tool string) bool {
	running := turn
	changed := false
	if l.Reported { // Claude Code's own report beats reading the transcript
		// Busy with the main thread between turns is its subagents at work:
		// FollowSubagents shows that.
		running = l.Busy && (turn || len(e.A.Subagents) == 0)
		if l.Blocked {
			if e.A.Status != model.Waiting {
				e.Apply(agent.Asked)
				e.A.Waiting = &model.Prompt{ID: e.NextPromptID(), Kind: "input",
					Title: "needs you", Context: "answer it in its own terminal"}
				return true
			}
			return false
		}
		if e.A.Status == model.Waiting { // answered elsewhere
			e.Apply(agent.Working)
			changed = true
		}
	}
	switch {
	case running && (e.A.Status != model.Running || e.Background):
		e.Apply(agent.Working)
		e.Background = false // the main thread is in a turn again
		e.A.Activity = nil
		e.A.Unseen = false
		changed = true
	case !running && e.A.Status == model.Running && !e.Background:
		e.Apply(agent.Done) // also clears the activity
		e.A.Unseen = true   // a turn finished while we watched
		changed = true
	}
	if running {
		cur := ""
		if e.A.Activity != nil {
			cur = e.A.Activity.Tool
		}
		if cur != tool {
			e.A.Activity = nil
			if tool != "" {
				e.A.Activity = &model.Activity{Tool: tool}
			}
			changed = true
		}
	}
	return changed
}
