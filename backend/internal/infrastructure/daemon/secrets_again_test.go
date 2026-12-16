package daemon

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/orca"
)

// secretText has a value the store redacts, also once lowercased (a prompt's
// title is).
const secretText = "Deploy with token=abcdef0123456789 now?"

// An app reporting the same thing again, with a secret in it, changes
// nothing on the deck: the watchers compare what they read as the store
// keeps it (redacted), so the agent isn't sent to every screen on every poll
// and its question keeps its id while you answer it.
func TestAppReportsWithSecretsTwiceChangeNothing(t *testing.T) {
	twice := func(t *testing.T, e *sessions.Entry, apply func(*sessions.Entry) bool, check func(first, second sessions.Entry)) {
		t.Helper()
		d := &Daemon{Store: store.New(nil, "test", "0")}
		d.Store.Add(e)
		changed := false
		report := func(x *sessions.Entry) bool { changed = apply(x); return changed }
		if d.Store.Update(e.A.ID, report); !changed {
			t.Fatal("first report: no change")
		}
		first, _ := d.Store.Get(e.A.ID)
		if d.Store.Update(e.A.ID, report); changed {
			second, _ := d.Store.Get(e.A.ID)
			t.Errorf("the same report again changed the agent: %+v -> %+v", first.A, second.A)
		}
		if check != nil {
			second, _ := d.Store.Get(e.A.ID)
			check(first, second)
		}
	}
	t.Run("cmux question", func(t *testing.T) {
		e := &sessions.Entry{External: true, SessionID: "s1", Session: sessions.Cmux("S1"), A: model.Agent{ID: "c11111", Tool: "claude", App: "cmux", Status: model.Running}}
		n := 0.0
		twice(t, e, func(x *sessions.Entry) bool {
			n++ // the hooks report again: a new updatedAt, the same question
			return cmux.Report{Session: cmux.Session{ID: "s1", Surface: "S1", Lifecycle: "needsInput", Body: secretText + "\n[Yes] [No]", Updated: n}}.Apply(x)
		}, func(first, second sessions.Entry) {
			if first.A.Waiting == nil || second.A.Waiting == nil || first.A.Waiting.ID != second.A.Waiting.ID {
				t.Errorf("the question got a new id: %+v -> %+v", first.A.Waiting, second.A.Waiting)
			}
		})
	})
	t.Run("cmux subagents", func(t *testing.T) {
		e := &sessions.Entry{External: true, SessionID: "s1", Session: sessions.Cmux("S1"), A: model.Agent{ID: "c22222", Tool: "claude", App: "cmux", Status: model.Running}}
		twice(t, e, func(x *sessions.Entry) bool {
			return cmux.Report{Session: cmux.Session{ID: "s1", Surface: "S1", Lifecycle: "running"}, Turn: true,
				Subagents: []model.Subagent{{ID: "a1", Title: secretText}}}.Apply(x)
		}, nil)
	})
	t.Run("orca activity", func(t *testing.T) {
		e := &sessions.Entry{External: true, Session: sessions.Orca("t1", "tab1:leaf1"), A: model.Agent{ID: "o11111", Tool: "codex", App: "orca", Status: model.Idle}}
		twice(t, e, orca.Report{Agent: orca.Agent{PaneKey: "tab1:leaf1", State: "working", ToolName: "Bash", ToolInput: secretText},
			Terminal: "t1", Title: "api"}.Apply, nil)
	})
	t.Run("orca subagents", func(t *testing.T) {
		e := &sessions.Entry{External: true, Session: sessions.Orca("t1", "tab1:leaf1"), A: model.Agent{ID: "o22222", Tool: "codex", App: "orca", Status: model.Idle}}
		twice(t, e, orca.Report{Agent: orca.Agent{PaneKey: "tab1:leaf1", State: "working",
			Subagents: []orca.Subagent{{ID: "a1", Description: secretText, State: "running"}}}, Terminal: "t1", Title: "api"}.Apply, nil)
	})
	t.Run("orca question", func(t *testing.T) {
		e := &sessions.Entry{External: true, Session: sessions.Orca("t1", "tab1:leaf1"), A: model.Agent{ID: "o33333", Tool: "codex", App: "orca", Status: model.Idle}}
		twice(t, e, orca.Report{Agent: orca.Agent{PaneKey: "tab1:leaf1", State: "blocked", StateStartedAt: 5, LastAssistantMessage: secretText},
			Terminal: "t1", Title: "api"}.Apply, nil)
	})
	t.Run("herdr", func(t *testing.T) {
		e := &sessions.Entry{External: true, Session: sessions.Herdr(sock, "w1:p2"), A: model.Agent{ID: "h11111", Tool: "claude", App: "herdr", Status: model.Idle}}
		twice(t, e, herdr.Report{Agent: herdr.Agent{PaneID: "w1:p2", Status: "blocked", StateChangeSeq: 3}, Title: "api",
			Screen: "─────────────\n " + secretText + "\n ❯ 1. Yes\n   2. No\n"}.Apply, nil)
	})
}
