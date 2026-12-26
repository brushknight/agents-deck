package orca

import (
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// Report is what the deck read of one Orca agent, for the agent it shows:
// Orca's state (from its own agent hooks), the Claude session in its
// worktree and what that session's transcript gained, and the screen when a
// new question appeared. It is read without the store's lock and applied
// under it.
type Report struct {
	Agent      Agent
	Terminal   string          // its terminal's handle now
	Title      string          // its name on the deck, from its tab
	Branch     string          // its worktree's branch ("" when not known)
	SessionID  string          // the Claude session in its worktree ("" when not known)
	Transcript string          // …and its transcript
	Tail       sessions.Report // the transcript, read for the session it will have (nil: nothing read)
	Screen     string          // the terminal's text when a new question appeared ("" if not read)
}

var _ sessions.Report = Report{}

// Apply folds the report into the agent.
func (r Report) Apply(e *sessions.Entry) bool {
	a := r.Agent
	changed := false
	if e.OrcaTerminal != r.Terminal {
		e.OrcaTerminal = r.Terminal
	}
	if r.SessionID != "" && e.SessionID != r.SessionID {
		e.SessionID, e.Transcript = r.SessionID, r.Transcript
		e.TranscriptTail.Reset()
		changed = true
	}
	if e.Transcript != "" && e.A.Tool == "claude" && r.Tail != nil && r.Tail.Apply(e) { // model, context, tokens, cost
		changed = true
	}
	if r.Title != e.A.Title { // renaming the tab in Orca renames the agent
		e.A.Title, changed = r.Title, true
	}
	if r.Branch != "" && r.Branch != e.A.Branch {
		e.A.Branch, changed = r.Branch, true
	}
	// The store keeps the prompt clipped and redacted, so compare it so.
	if p := claude.ClipText(a.Prompt, 280); a.Prompt != "" && p != e.A.LastPrompt {
		e.A.LastPrompt, changed = p, true
	}
	if a.UpdatedAt > 0 && e.MarkActiveStep(time.UnixMilli(a.UpdatedAt)) { // Orca's own time
		changed = true
	}
	if ApplyState(e, a, r.Screen) {
		changed = true
	}
	if claude.PutSubagents(e, subagents(a)) { // compared redacted, as the store keeps them
		changed = true
	}
	return changed
}

// ApplyState maps Orca's state onto the agent; screen (may be "") is the
// terminal's text when a new prompt appeared.
func ApplyState(e *sessions.Entry, a Agent, screen string) bool {
	changed := false
	switch {
	case a.State == "working" && !a.Interrupted:
		if e.A.Status != model.Running {
			e.ApplyAt(agent.Working, StateSince(a))
			e.A.Unseen = false
			changed = true
		}
		var act *model.Activity
		if a.ToolName != "" {
			// Redacted, as the store keeps it, so the same call isn't a change on every poll.
			act = &model.Activity{Tool: a.ToolName, Detail: claude.ClipText(a.ToolInput, 200)}
		}
		if !claude.SameActivity(act, e.A.Activity) {
			e.A.Activity, changed = act, true
		}
	case a.State == "blocked" || a.State == "waiting":
		if e.A.Status != model.Waiting || e.OrcaTurn != a.StateStartedAt {
			e.ApplyAt(agent.Asked, StateSince(a))
			e.A.Waiting = prompt(e, a, screen)
			e.OrcaTurn = a.StateStartedAt
			changed = true
		}
	default: // done (or interrupted)
		if e.A.Status != model.Idle {
			if e.A.Status == model.Running || e.A.Status == model.Waiting {
				e.A.Unseen = true // a turn finished while we watched
			}
			e.ApplyAt(agent.Done, StateSince(a))
			changed = true
		}
	}
	return changed
}

// StateSince is when the agent's state started, by Orca's clock (zero: not
// known). A turn interrupted ends when Orca last heard of it.
func StateSince(a Agent) time.Time {
	ms := a.StateStartedAt
	if a.Interrupted && a.UpdatedAt > 0 {
		ms = a.UpdatedAt
	}
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// prompt builds what the agent is asking, with the options read off its
// screen when they're there.
func prompt(e *sessions.Entry, a Agent, screen string) *model.Prompt {
	if p := claude.ScreenFormPrompt(e, screen); p != nil {
		p.Context += " · in Orca" // a question form: its tab on screen
		return p
	}
	if a.ToolName == "" {
		detail := a.LastAssistantMessage
		p := &model.Prompt{ID: e.NextPromptID(), Kind: "input", Title: "needs you", Detail: claude.ClipText(detail, 2000),
			Context: "answer it in Orca"}
		if opts := claude.ParseOptions(screen); len(opts) >= 2 {
			p.Kind, p.Options = "question", opts
		}
		return p
	}
	p := claude.PromptFor(e, a.ToolName, claude.SummaryInput(a.ToolName, a.ToolInput))
	p.Context = strings.TrimSuffix(p.Context, " · Orca") + " · in Orca"
	if opts := claude.ParseOptions(screen); len(opts) >= 2 {
		p.Options = opts
		if p.Kind == "input" {
			p.Kind = "question"
		}
	} else if p.Kind == "question" && len(p.Options) == 0 {
		p.Kind = "input"
	}
	if p.Kind == "question" && p.Title == "" {
		p.Title = strings.ToLower(claude.ClipText(a.ToolInput, 200))
	}
	return p
}

// subagents are the agent's subagents still at work.
func subagents(a Agent) []model.Subagent {
	var out []model.Subagent
	for _, s := range a.Subagents {
		if s.State == "done" || s.State == "completed" {
			continue
		}
		out = append(out, model.Subagent{ID: s.ID, Title: s.Description, Type: s.AgentType})
	}
	return out
}
