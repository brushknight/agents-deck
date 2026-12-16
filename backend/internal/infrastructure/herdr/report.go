package herdr

import (
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// Report is what the deck read of one herdr agent, for the agent it shows:
// herdr's state, the Claude session in its pane and what that session's
// transcript gained, and the screen when a new question appeared. It is read
// without the store's lock and applied under it.
type Report struct {
	Agent      Agent
	Title      string          // its name on the deck, from herdr
	SessionID  string          // the Claude session in its pane ("" when not known)
	Transcript string          // …and its transcript
	Tail       sessions.Report // the transcript, read for the session it will have (nil: nothing read)
	Tool       string          // the tool call it is in (from the transcript)
	Screen     string          // the pane's text when a new question appeared ("" if not read)
}

var _ sessions.Report = Report{}

// Apply folds the report into the agent.
func (r Report) Apply(e *sessions.Entry) bool {
	changed := false
	e.HerdrPane = r.Agent.PaneID
	if r.SessionID != "" && e.SessionID != r.SessionID {
		e.SessionID, e.Transcript = r.SessionID, r.Transcript
		e.TranscriptTail.Reset()
		changed = true
	}
	if e.A.Tool == "claude" && r.Tail != nil && r.Tail.Apply(e) { // model, context, tokens, cost
		changed = true
	}
	if r.Title != e.A.Title && e.A.AITitle == "" {
		e.A.Title, changed = r.Title, true
	}
	if dir := r.Agent.Dir(); dir != "" && dir != e.A.Cwd {
		e.A.Cwd, e.A.Folder, changed = dir, filepath.Base(dir), true
	}
	return ApplyState(e, r.Agent, r.Tool, r.Screen) || changed
}

// ApplyState maps herdr's status onto the agent; tool is the tool call the
// agent is in (from its transcript), screen (may be "") the pane's text when
// a new prompt appeared.
func ApplyState(e *sessions.Entry, a Agent, tool, screen string) bool {
	changed := false
	switch a.Status {
	case "working":
		// herdr gives no times: while it says the agent works, the service
		// logs now (a Claude agent's transcript, when known, is exact).
		if e.MarkActiveStep(time.Now().UTC()) {
			changed = true
		}
		if e.A.Status != model.Running {
			e.Apply(agent.Working)
			e.A.Unseen = false
			changed = true
		}
		var act *model.Activity
		if tool != "" {
			act = &model.Activity{Tool: tool}
		}
		if !claude.SameActivity(act, e.A.Activity) {
			e.A.Activity, changed = act, true
		}
	case "blocked":
		if e.A.Status != model.Waiting || e.HerdrTurn != a.StateChangeSeq {
			e.Apply(agent.Asked)
			e.A.Waiting = claude.ScreenPrompt(e, tool, screen, "herdr")
			e.HerdrTurn = a.StateChangeSeq
			changed = true
		}
	default: // idle, done (finished, not looked at yet in herdr), unknown
		unseen := a.Status == "done"
		if e.A.Status != model.Idle || e.A.Unseen != unseen {
			e.Apply(agent.Done)
			e.A.Unseen = unseen
			changed = true
		}
	}
	return changed
}
