package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionevent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// socketLocal is the unix socket's controller: it notes each hook and each
// start, and fails them with err.
type socketLocal struct {
	controller.Controller
	hooks   []string
	created []controller.CreateOpts
	err     error
}

func (l *socketLocal) Hook(agent string, body []byte) error {
	l.hooks = append(l.hooks, agent+" "+string(body))
	return l.err
}
func (l *socketLocal) Create(o controller.CreateOpts) (string, error) {
	l.created = append(l.created, o)
	if l.err != nil {
		return "", l.err
	}
	return "n3w0n3", nil
}
func (l *socketLocal) ResumeSession(string, string, string) (string, error) { return "", nil }
func (l *socketLocal) HistoryJSON() any                                     { return nil }

// lineCount counts the audit lines the bus writes.
type lineCount struct{ n int }

func (c *lineCount) Command(context.Context, access.Caller, string, error) { c.n++ }
func (c *lineCount) Line(context.Context, access.Caller, bus.Line)         { c.n++ }

// A hook and a start from the CLI reach the socket's controller as they
// came, every option of a start included, with its answer and its error
// as it gave them; neither writes an audit line, done or failed. Without
// a controller, each says so and nothing runs.
func TestSocket(t *testing.T) {
	local := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	l := &socketLocal{}
	audit := &lineCount{}
	b := bus.New(nil, audit, nil)
	RegisterSocket(b, NewSocket(func(context.Context) controller.LocalController { return l }))
	if _, err := bus.Send[sessionevent.SessionEventCommand, Unaudited](context.Background(), b,
		sessionevent.SessionEventCommand{AgentID: "k3f9a2", Body: []byte(`{"hook_event_name": "Stop"}`), Caller: local}); err != nil {
		t.Fatal(err)
	}
	got, err := bus.Send[agentstart.LocalStartCommand, LocalStarted](context.Background(), b,
		agentstart.LocalStartCommand{Opts: controller.CreateOpts{Dir: "/work/new", Title: "notes", Tool: "sim", Account: "work", Speed: 2, Patience: 5}, Caller: local})
	if err != nil || got.ID != "n3w0n3" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(l.hooks) != 1 || l.hooks[0] != `k3f9a2 {"hook_event_name": "Stop"}` {
		t.Errorf("hooks: %q", l.hooks)
	}
	if want := (controller.CreateOpts{Dir: "/work/new", Title: "notes", Tool: "sim", Account: "work", Speed: 2, Patience: 5}); len(l.created) != 1 || l.created[0] != want {
		t.Errorf("created: %+v", l.created)
	}
	l.err = errors.New("made-up failure")
	if _, err := bus.Send[sessionevent.SessionEventCommand, Unaudited](context.Background(), b,
		sessionevent.SessionEventCommand{Caller: local}); err != l.err {
		t.Errorf("hook: %v", err)
	}
	if _, err := bus.Send[agentstart.LocalStartCommand, LocalStarted](context.Background(), b,
		agentstart.LocalStartCommand{Caller: local}); err != l.err {
		t.Errorf("start: %v", err)
	}
	if audit.n != 0 {
		t.Errorf("%d audit lines", audit.n)
	}

	none := bus.New(nil, nil, nil)
	RegisterSocket(none, NewSocket(func(context.Context) controller.LocalController { return nil }))
	if _, err := bus.Send[sessionevent.SessionEventCommand, Unaudited](context.Background(), none,
		sessionevent.SessionEventCommand{Caller: local}); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Errorf("hook with no controller: %v", err)
	}
	if _, err := bus.Send[agentstart.LocalStartCommand, LocalStarted](context.Background(), none,
		agentstart.LocalStartCommand{Caller: local}); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Errorf("start with no controller: %v", err)
	}
}
