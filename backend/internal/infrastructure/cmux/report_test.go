package cmux

import (
	"testing"
	"time"

	sessionport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// newTail is a transcript read for path from its start: it applies only to
// an agent on path whose tail starts over (offset 0, no partial line).
type newTail struct{ path, model string }

func (r newTail) Apply(e *sessionport.Entry) bool {
	if e.Transcript != r.path || e.Offset != 0 || e.Pending != "" {
		return false
	}
	e.A.Model = r.model
	e.Offset = 1 // read
	return true
}

// The report moves the agent to its surface and session, reads the new
// session's transcript from its start, and puts its subagents and state.
func TestReportAppliesTheAgent(t *testing.T) {
	e := &sessionport.Entry{External: true, SessionID: "s-old", Transcript: "/work/old.jsonl", Session: sessionport.Cmux("surf-old")}
	e.Offset, e.Pending = 900, `{"type":"assi`
	e.A = model.Agent{ID: "c12345", Tool: "claude", App: "cmux", Status: model.Idle, Cwd: "/work/api", Folder: "api"}
	r := Report{
		Session:   Session{ID: "s-new", Surface: "surf-new", Cwd: "/work/web", Transcript: "/work/new.jsonl", Lifecycle: "running", Updated: 100},
		Tail:      newTail{"/work/new.jsonl", "claude-test"},
		Subagents: []model.Subagent{{ID: "a1", Title: "look"}},
		Turn:      true, Tool: "Read",
	}
	if !r.Apply(e) {
		t.Fatal("no change")
	}
	if e.CmuxSurface != "surf-new" || e.SessionID != "s-new" || e.Transcript != "/work/new.jsonl" || e.A.Model != "claude-test" {
		t.Fatalf("handle, session or transcript: %+v model %q", e.Session, e.A.Model)
	}
	if e.A.Cwd != "/work/web" || e.A.Folder != "web" || len(e.A.Subagents) != 1 {
		t.Fatalf("folder or subagents: %+v", e.A)
	}
	if e.A.Status != model.Running || e.A.Activity == nil || e.A.Activity.Tool != "Read" || !e.A.LastActive.Equal(time.Unix(100, 0)) {
		t.Fatalf("state: %+v", e.A)
	}
}

// A question cmux's hooks report again, the same as the one the agent holds
// (as the store keeps it), is not a new question.
func TestReportSameQuestionAgain(t *testing.T) {
	e := &sessionport.Entry{External: true, SessionID: "s1", Session: sessionport.Cmux("surf")}
	e.A = model.Agent{ID: "c12345", Tool: "claude", App: "cmux", Status: model.Running}
	body := "Do you prefer red or blue?\n[Red] [Blue]"
	r := Report{Session: Session{ID: "s1", Surface: "surf", Lifecycle: "needsInput", Body: body, Updated: 1}}
	if !r.Apply(e) || e.A.Status != model.Waiting || e.A.Waiting == nil {
		t.Fatalf("asked: %+v", e.A)
	}
	redact.Prompt(e.A.Waiting) // as the store keeps it
	first := e.A.Waiting.ID
	r.Session.Updated = 2
	if r.Apply(e) || e.A.Waiting.ID != first {
		t.Fatalf("the same question again made a new one: %+v", e.A.Waiting)
	}
}
