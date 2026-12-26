package demo

import (
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A demo restart keeps the agent's session and continues its transcript,
// as a real resume does; shells and busy agents are skipped.
func TestDemoRestartKeepsTheConversation(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	old := restartStep
	restartStep = 5 * time.Millisecond
	defer func() { restartStep = old }()
	d := &Demo{St: store.New(nil, "demo", "0")}
	d.St.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "checkout-api", Tool: "claude", Status: model.Idle}})
	d.St.Add(&sessions.Entry{A: model.Agent{ID: "busy01", Tool: "claude", Status: model.Running}})
	d.St.Add(&sessions.Entry{A: model.Agent{ID: "shell1", Tool: "shell", Status: model.Idle}})

	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Fatalf("restart: %+v", r)
	}
	var r model.RestartResult
	for range 200 {
		if r = d.RestartStatus("k3f9a2"); r.Result != model.RestartStarted {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if r.Result != model.RestartDone {
		t.Fatalf("result %+v", r)
	}
	e, _ := d.St.Get("k3f9a2")
	session, tr := e.SessionID, e.Transcript
	b := d.Transcript("k3f9a2")
	if !strings.Contains(b, "the conversation so far") || !strings.Contains(b, "resumed by a restart") ||
		strings.Count(b, session) != 2 || e.A.Status != model.Idle {
		t.Fatalf("after: status %s\n%s", e.A.Status, b)
	}
	// A second restart: the same session and transcript again, one more line.
	d.Restart("k3f9a2", false, false)
	for range 200 {
		if d.RestartStatus("k3f9a2").Result == model.RestartDone && strings.Count(d.Transcript("k3f9a2"), "resumed by a restart") == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e2, _ := d.St.Get("k3f9a2"); e2.SessionID != session || e2.Transcript != tr || strings.Count(d.Transcript("k3f9a2"), "resumed by a restart") != 2 {
		t.Fatalf("second restart changed the conversation: %q %q\n%s", e2.SessionID, e2.Transcript, d.Transcript("k3f9a2"))
	}
	for id, want := range map[string]string{"busy01": "busy: working", "shell1": "a shell"} {
		if r := d.Restart(id, false, false); r.Result != model.RestartSkipped || !strings.HasPrefix(r.Reason, want) {
			t.Errorf("%s: %+v", id, r)
		}
	}
}
