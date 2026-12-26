package store

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// scrub takes secrets and local paths out of the agent text the deck shows
// and sends. A Telegram prompt's files under the store's Telegram folder go
// by name only (model.PromptFileNames, before redaction, which could break up
// a folder's name). Secrets: the
// last prompt and answer, the session's title, what it is doing, the
// question it waits on, its subagents' tasks and its error. The store calls it on every
// change, so /v1, the dashboard, MCP, Deck Link and the saved state only ever
// hold the redacted text. redact.String leaves clean text as it is, so
// scrubbing twice changes nothing.
//
// Watchers that compare what they read with what the store holds compare
// against redact.String of what they read (CleanPrompt for a prompt).
func (s *Store) scrub(e *sessions.Entry) {
	a := &e.A
	a.LastPrompt = redact.String(model.PromptFileNames(s.Telegram, a.LastPrompt))
	a.LastAnswer = redact.String(a.LastAnswer)
	a.AITitle = redact.String(a.AITitle)
	if len(a.Results) > 0 { // a new slice, never a write to the watcher's
		var kept []string
		for _, l := range a.Results {
			if results.Link(l) && redact.String(l) == l && len(kept) < results.MaxLinks {
				kept = append(kept, l)
			}
		}
		a.Results = kept
	}
	// The activity and the error are pointers a watcher may still hold and
	// read: a redacted one is a new value, never a write to theirs.
	if a.Activity != nil {
		if d := redact.String(a.Activity.Detail); d != a.Activity.Detail {
			act := *a.Activity
			act.Detail = d
			a.Activity = &act
		}
	}
	CleanPrompt(a.Waiting)
	for i := range a.Subagents {
		a.Subagents[i].Title = redact.String(a.Subagents[i].Title)
	}
	// The error is redacted where it is read; this is a second line, for any
	// other place that sets one.
	if a.Error != nil {
		if m := redact.String(a.Error.Message); m != a.Error.Message {
			a.Error = &model.ErrInfo{Message: m}
		}
	}
}

// CleanPrompt redacts a prompt's text in place, as the store keeps it
// (redact.Prompt).
func CleanPrompt(p *model.Prompt) { redact.Prompt(p) }
