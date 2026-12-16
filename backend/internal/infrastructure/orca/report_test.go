package orca

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// newTail is a transcript read for path from its start: it applies only to
// an agent on path whose tail starts over (offset 0, no partial line).
type newTail struct{ path, model string }

func (r newTail) Apply(e *sessions.Entry) bool {
	if e.Transcript != r.path || e.Offset != 0 || e.Pending != "" {
		return false
	}
	e.A.Model = r.model
	e.Offset = 1 // read
	return true
}

func claudeEntry() *sessions.Entry {
	e := &sessions.Entry{External: true, SessionID: "s-old", Transcript: "/work/old.jsonl", Session: sessions.Orca("t-old", "tab1:leaf1")}
	e.Offset, e.Pending = 900, `{"type":"assi`
	e.A = model.Agent{ID: "o12345", Tool: "claude", App: "orca", Status: model.Idle, Title: "api"}
	return e
}

// The report moves the agent to its terminal now and to the session in its
// worktree, starting that session's transcript from its start, and folds in
// what the transcript gained, Orca's state, the prompt and the subagents.
func TestReportAppliesTheAgent(t *testing.T) {
	e := claudeEntry()
	r := Report{
		Agent: Agent{PaneKey: "tab1:leaf1", State: "working", Prompt: "fix the login race", ToolName: "Bash", ToolInput: "go test ./...",
			Subagents: []Subagent{{ID: "s1", Description: "look", State: "running"}, {ID: "s2", State: "done"}}},
		Terminal: "t-new", Title: "login", Branch: "main",
		SessionID: "s-new", Transcript: "/work/new.jsonl", Tail: newTail{"/work/new.jsonl", "claude-test"},
	}
	if !r.Apply(e) {
		t.Fatal("no change")
	}
	if e.OrcaTerminal != "t-new" || e.OrcaPane != "tab1:leaf1" || e.SessionID != "s-new" || e.Transcript != "/work/new.jsonl" {
		t.Fatalf("handle or session: %+v", e.Session)
	}
	if e.A.Model != "claude-test" {
		t.Fatalf("the new transcript wasn't read from its start: model %q", e.A.Model)
	}
	if e.A.Title != "login" || e.A.Branch != "main" || e.A.LastPrompt != "fix the login race" {
		t.Fatalf("names: %+v", e.A)
	}
	if e.A.Status != model.Running || e.A.Activity == nil || e.A.Activity.Detail != "go test ./..." {
		t.Fatalf("state: %+v %+v", e.A, e.A.Activity)
	}
	if len(e.A.Subagents) != 1 || e.A.Subagents[0].ID != "s1" {
		t.Fatalf("subagents: %+v", e.A.Subagents)
	}
	if r.Apply(e) {
		t.Error("the same report again: no change")
	}
}

// A report for the session the agent already has keeps its place in the
// transcript; an agent that isn't Claude gets no transcript.
func TestReportKeepsTheTail(t *testing.T) {
	e := claudeEntry()
	(Report{Agent: Agent{State: "done"}, Terminal: "t-old", Title: "api", SessionID: "s-old", Transcript: "/work/old.jsonl",
		Tail: newTail{"/work/old.jsonl", "claude-test"}}).Apply(e)
	if e.Offset != 900 || e.A.Model != "" {
		t.Fatalf("same session: offset %d model %q", e.Offset, e.A.Model)
	}
	e = claudeEntry()
	e.A.Tool = "codex"
	(Report{Agent: Agent{State: "done"}, Terminal: "t-old", SessionID: "s-new", Transcript: "/work/new.jsonl",
		Tail: newTail{"/work/new.jsonl", "claude-test"}}).Apply(e)
	if e.A.Model != "" {
		t.Fatalf("a codex agent read a Claude transcript: model %q", e.A.Model)
	}
}

// A new question in Orca: the agent waits, once per question.
func TestReportAsks(t *testing.T) {
	e := claudeEntry()
	r := Report{Agent: Agent{State: "blocked", StateStartedAt: 7, LastAssistantMessage: "red or blue?"}, Terminal: "t-old", Title: "api",
		Screen: "red or blue?\n❯ 1. Red\n  2. Blue\n"}
	if !r.Apply(e) || e.A.Status != model.Waiting || e.A.Waiting == nil || e.A.Waiting.Kind != "question" || len(e.A.Waiting.Options) != 2 || e.OrcaTurn != 7 {
		t.Fatalf("asked: %+v %+v", e.A, e.A.Waiting)
	}
	if r.Apply(e) {
		t.Error("the same question again: no change")
	}
}
