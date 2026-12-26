package cmux

import (
	"path/filepath"
	"strings"
	"time"

	sessionport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// Report is what the deck read of one cmux session, for the agent it shows:
// what cmux's hooks last said, what its transcript gained, and the screen
// when a new question appeared. It is read without the store's lock and
// applied under it.
type Report struct {
	Session     Session
	Tail        sessionport.Report // the transcript, read for Session's (nil: nothing read)
	Subagents   []model.Subagent   // its subagents at work, from the transcript
	Turn        bool               // the main thread is in a turn (from the transcript)
	Tool        string             // the tool call it is in (from the transcript)
	Interrupted time.Time          // when the transcript last shows a turn interrupted (zero if not)
	Screen      string             // the terminal's text when a new question appeared ("" if not read)
}

var _ sessionport.Report = Report{}

// Apply folds the report into the session's agent.
func (r Report) Apply(e *sessionport.Entry) bool {
	s := r.Session
	changed := false
	e.CmuxSurface = s.Surface
	if e.SessionID != s.ID {
		e.SessionID, e.Transcript = s.ID, s.Transcript
		e.TranscriptTail.Reset()
		changed = true
	}
	if r.Tail != nil && r.Tail.Apply(e) { // model, context, tokens, cost, title
		changed = true
	}
	changed = claude.PutSubagents(e, r.Subagents) || changed
	// cmux's hooks hear the subagents too: "running" with the main
	// thread between turns is them at work.
	background := !r.Turn && len(e.A.Subagents) > 0
	if s.Cwd != "" && s.Cwd != e.A.Cwd {
		e.A.Cwd, e.A.Folder, changed = s.Cwd, filepath.Base(s.Cwd), true
	}
	if s.Updated > 0 && e.MarkActiveStep(seconds(s.Updated)) { // cmux's hooks' own time
		changed = true
	}
	changed = ApplyState(e, s, r.Tool, r.Screen, r.Interrupted, background) || changed
	return claude.FollowSubagents(e) || changed
}

// ApplyState maps the state cmux's hooks report onto the agent; tool is the
// tool call the agent is in (from its transcript), screen (may be "") the
// terminal's text when a new question appeared, interrupted when the
// transcript last shows a turn interrupted (zero if not), background when
// only its subagents work (the main thread is between turns).
func ApplyState(e *sessionport.Entry, s Session, tool, screen string, interrupted time.Time, background bool) bool {
	changed := false
	state := s.Lifecycle
	// No hook runs when a turn is interrupted: an interrupt after the hooks'
	// last report ends the turn they report.
	stopped := !interrupted.IsZero() && interrupted.After(seconds(s.Updated))
	at := Since(s) // when the state started, by the hooks' clock
	if stopped {
		state, at = "idle", interrupted
	}
	switch state {
	case "running":
		if background {
			if e.A.Status == model.Running && !e.Background {
				e.Apply(agent.Done) // the main thread's turn is over; FollowSubagents shows the subagents
				e.A.Unseen = true
				changed = true
			}
			break
		}
		if e.A.Status != model.Running || e.Background {
			e.Background = false
			e.ApplyAt(agent.Working, at)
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
	case "needsInput":
		if e.CmuxTurn == s.Updated {
			break // handled this report already (or answered it from the deck)
		}
		held := e.Form // building the prompt sets a new form; the held question keeps its own
		p := claude.ScreenPrompt(e, tool, screen, "cmux")
		if screen == "" { // no access to the screen: the hook's note
			p = bodyPrompt(p, s.Body)
		}
		e.CmuxTurn = s.Updated
		if e.A.Status == model.Waiting && samePrompt(p, e.A.Waiting) {
			e.Form = held // so "next" on a pick-any tab is still typed as Tab
			break         // the same question, reported again
		}
		e.ApplyAt(agent.Asked, at)
		e.A.Waiting = p
		changed = true
	default: // idle
		if e.Background && e.A.Status == model.Running {
			break // its subagents work on (FollowSubagents ends it)
		}
		if e.A.Status == model.Running || e.A.Status == model.Waiting {
			e.ApplyAt(agent.Done, at) // also clears the activity
			e.A.Unseen = !stopped     // a turn finished while we watched (you stopped it yourself)
			changed = true
		}
	}
	return changed
}

// Since is when the session's state started, by the clock of cmux's hooks
// (zero: not known).
func Since(s Session) time.Time {
	if s.Updated <= 0 {
		return time.Time{}
	}
	return seconds(s.Updated)
}

// seconds turns cmux's timestamps (seconds since 1970) into a time.
func seconds(s float64) time.Time {
	return time.UnixMilli(int64(s * 1000))
}

// bodyPrompt fills a prompt from the hook's last note ("Do you prefer red or
// blue?\n[Red] [Blue]") when the screen can't be read; it's answered in cmux.
func bodyPrompt(p *model.Prompt, body string) *model.Prompt {
	first, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	if first != "" && p.Title == "needs you" {
		p.Title = strings.ToLower(claude.ClipText(first, 200))
	}
	if p.Kind == "question" && len(p.Options) == 0 {
		p.Kind = "input"
	}
	return p
}

// samePrompt compares a prompt read from the screen (a) with the one the
// agent holds (b), which the store keeps redacted: a is redacted first.
func samePrompt(a, b *model.Prompt) bool {
	redact.Prompt(a)
	if a == nil || b == nil || a.Title != b.Title || a.Detail != b.Detail || len(a.Options) != len(b.Options) {
		return false
	}
	for i := range a.Options {
		if a.Options[i].Key != b.Options[i].Key || a.Options[i].Label != b.Options[i].Label {
			return false
		}
	}
	return true
}
