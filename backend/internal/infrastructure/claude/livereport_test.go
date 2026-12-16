package claude

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

type modelTail string

func (m modelTail) Apply(e *sessions.Entry) bool { e.A.Model = string(m); return true }

// A watched session's report puts its terminal, what its transcript gained,
// its subagents and its turn.
func TestLiveReport(t *testing.T) {
	e := &sessions.Entry{External: true, SessionID: "s1", Transcript: "/work/s1.jsonl"}
	e.A = model.Agent{ID: "l12345", Tool: "claude", Status: model.Idle}
	r := LiveReport{Live: Live{TTY: "/dev/ttys009", ShortID: "ab12"}, Tail: modelTail("claude-test"),
		Subagents: []model.Subagent{{ID: "a1"}}, Turn: true, Tool: "Grep"}
	if !r.Apply(e) {
		t.Fatal("no change")
	}
	if e.LiveTTY != "/dev/ttys009" || e.LiveAttach != "ab12" || e.A.Model != "claude-test" || len(e.A.Subagents) != 1 {
		t.Fatalf("terminal, transcript or subagents: %+v", e)
	}
	if e.A.Status != model.Running || e.A.Activity == nil || e.A.Activity.Tool != "Grep" {
		t.Fatalf("turn: %+v", e.A)
	}
	// Without a read nothing is folded in, and the turn ends.
	r = LiveReport{Live: r.Live}
	e.A.Model = ""
	if !r.Apply(e) || e.A.Model != "" || e.A.Status != model.Idle || !e.A.Unseen {
		t.Fatalf("turn over: %+v", e.A)
	}
}

// Subagents are compared with their titles redacted, as the store keeps
// them, and the list given is left as it was (it may be shared).
func TestPutSubagentsComparesRedacted(t *testing.T) {
	read := []model.Subagent{{ID: "a1", Title: "deploy with token=abcdef0123456789"}}
	e := &sessions.Entry{}
	if !PutSubagents(e, read) || e.A.Subagents[0].Title != "deploy with token=[redacted:secret]" {
		t.Fatalf("put: %+v", e.A.Subagents)
	}
	if PutSubagents(e, read) {
		t.Error("the same subagents again: a change")
	}
	if read[0].Title != "deploy with token=abcdef0123456789" {
		t.Errorf("the list given was changed: %q", read[0].Title)
	}
}

// Every subagent's title is compared redacted, and a title that changes is
// a change even when the count stays the same.
func TestPutSubagentsEveryTitle(t *testing.T) {
	read := func() []model.Subagent {
		return []model.Subagent{{ID: "a1", Title: "one token=abcdef0123456789"}, {ID: "a2", Title: "two token=zyxwvu9876543210"}}
	}
	e := &sessions.Entry{}
	PutSubagents(e, read())
	for _, s := range e.A.Subagents {
		if !strings.Contains(s.Title, "[redacted") {
			t.Fatalf("not redacted: %q", s.Title)
		}
	}
	if PutSubagents(e, read()) {
		t.Error("the same subagents again: a change")
	}
	other := read()
	other[1].Title = "two, done differently"
	if !PutSubagents(e, other) {
		t.Error("a title changed, the count didn't: no change")
	}
}
