package herdr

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
	e := &sessions.Entry{External: true, SessionID: "s-old", Transcript: "/work/old.jsonl", Session: sessions.Herdr("/run/herdr.sock", "w1:p1")}
	e.Offset, e.Pending = 900, `{"type":"assi`
	e.A = model.Agent{ID: "h12345", Tool: "claude", App: "herdr", Status: model.Idle, Title: "api", Cwd: "/work/api", Folder: "api"}
	return e
}

// The report follows the agent's pane as it moves, and the session in it,
// reading that session's transcript from its start.
func TestReportAppliesTheAgent(t *testing.T) {
	e := claudeEntry()
	r := Report{Agent: Agent{PaneID: "w2:p3", Status: "working", Cwd: "/work/web"}, Title: "web",
		SessionID: "s-new", Transcript: "/work/new.jsonl", Tail: newTail{"/work/new.jsonl", "claude-test"}, Tool: "Edit"}
	if !r.Apply(e) {
		t.Fatal("no change")
	}
	if e.HerdrPane != "w2:p3" || e.HerdrSocket != "/run/herdr.sock" || e.SessionID != "s-new" || e.Transcript != "/work/new.jsonl" {
		t.Fatalf("handle or session: %+v", e.Session)
	}
	if e.A.Model != "claude-test" {
		t.Fatalf("the new transcript wasn't read from its start: model %q", e.A.Model)
	}
	if e.A.Title != "web" || e.A.Cwd != "/work/web" || e.A.Folder != "web" {
		t.Fatalf("names: %+v", e.A)
	}
	if e.A.Status != model.Running || e.A.Activity == nil || e.A.Activity.Tool != "Edit" {
		t.Fatalf("state: %+v", e.A)
	}
}

// Without a session from herdr the agent keeps its own, and its place in
// the transcript; a title Claude gave it stays.
func TestReportKeepsTheSession(t *testing.T) {
	e := claudeEntry()
	e.A.AITitle = "Fix the login race"
	(Report{Agent: Agent{PaneID: "w1:p1", Status: "idle"}, Title: "w1", Tail: newTail{"/work/old.jsonl", "claude-test"}}).Apply(e)
	if e.SessionID != "s-old" || e.Offset != 900 || e.A.Model != "" || e.A.Title != "api" {
		t.Fatalf("kept: session %q offset %d model %q title %q", e.SessionID, e.Offset, e.A.Model, e.A.Title)
	}
}
