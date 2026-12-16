package claude

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// The apps that run Claude Code themselves (Orca, herdr, cmux) say only
// that an agent waits; what it asks is read off its screen with these.

// ScreenPrompt builds what an agent in app (herdr, cmux) is asking from its
// screen: the dialog's question and options, and the tool call it waits on
// when the transcript already has it.
func ScreenPrompt(e *sessions.Entry, tool, screen, app string) *model.Prompt {
	if p := ScreenFormPrompt(e, screen); p != nil {
		p.Context += " · in " + app // a question form: its tab on screen
		return p
	}
	title, detail := ScreenQuestion(screen)
	p := &model.Prompt{ID: e.NextPromptID(), Kind: "input", Title: "needs you", Context: "answer it in " + app}
	if tool != "" {
		p = PromptFor(e, tool, SummaryInput(tool, ""))
		p.Context = strings.TrimSuffix(p.Context, " · Orca") + " · in " + app
	}
	if title != "" {
		p.Title, p.Detail = strings.ToLower(ClipText(title, 200)), detail
	}
	if opts := ParseOptions(screen); len(opts) >= 2 {
		p.Options = opts
		if p.Kind == "input" {
			p.Kind = "question"
		}
	} else if p.Kind == "question" && len(p.Options) == 0 {
		p.Kind = "input"
	}
	return p
}

var (
	firstOptionRe = regexp.MustCompile(`^[\s│|]*(?:[❯›>]\s*)?1[.)]\s+\S`)
	ruleRe        = regexp.MustCompile(`^\s*[─━-]{8,}\s*$`)
)

// ScreenQuestion reads a Claude Code dialog off the screen: the lines
// between the rule it starts with and its first option. title is the last of
// them (the question), detail the ones above it.
func ScreenQuestion(screen string) (title, detail string) {
	lines := strings.Split(screen, "\n")
	end := -1
	for i, l := range lines {
		if firstOptionRe.MatchString(l) {
			end = i
		}
	}
	if end < 0 {
		return "", ""
	}
	start := end - 8
	for i := end - 1; i >= 0 && i >= end-12; i-- {
		if ruleRe.MatchString(lines[i]) {
			start = i + 1
			break
		}
	}
	var keep []string
	for _, l := range lines[max(start, 0):end] {
		if t := strings.TrimSpace(strings.Trim(l, " │|╭╮╰╯☐☒✔")); t != "" {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		return "", ""
	}
	return keep[len(keep)-1], ClipText(strings.Join(keep[:len(keep)-1], "\n"), 2000)
}

// SummaryInput rebuilds a tool input from an app's one-line summary of the
// call (the command, path, url or pattern), enough for the prompt's title
// and detail.
func SummaryInput(tool, summary string) json.RawMessage {
	key := "command"
	switch tool {
	case "Read", "Edit", "MultiEdit", "Write", "NotebookEdit":
		key = "file_path"
	case "WebFetch":
		key = "url"
	case "WebSearch":
		key = "query"
	case "Grep", "Glob":
		key = "pattern"
	case "AskUserQuestion":
		b, _ := json.Marshal(map[string]any{"questions": []map[string]any{{"question": summary}}})
		return b
	}
	b, _ := json.Marshal(map[string]string{key: summary})
	return b
}

// ClipText is s without the spaces around it, redacted, then cut to n runes
// ("…" last). Agent text is redacted before any cut, and before it is lower
// cased: a cut or lower-cased secret can be too short or too plain for
// redaction to know.
func ClipText(s string, n int) string {
	return redact.Clip(strings.TrimSpace(s), n)
}

// SameActivity: a and b show the same activity (both none, or equal).
func SameActivity(a, b *model.Activity) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// PutSubagents sets the agent's subagents and says whether they changed.
// The store keeps their titles redacted, so they are compared so: a
// subagent whose task names a secret is not a change on every read.
func PutSubagents(e *sessions.Entry, subs []model.Subagent) bool {
	subs = redactTitles(subs)
	if slices.Equal(subs, e.A.Subagents) {
		return false
	}
	e.A.Subagents = subs
	return true
}

// redactTitles is subs with their titles redacted, as the store keeps them
// (a copy: subs may be shared).
func redactTitles(subs []model.Subagent) []model.Subagent {
	out, copied := subs, false
	for i, s := range subs {
		if t := redact.String(s.Title); t != s.Title {
			if !copied {
				out, copied = slices.Clone(subs), true
			}
			out[i].Title = t
		}
	}
	return out
}
