package claude

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/model"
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
