package bus

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// told is a result that words its own audit lines.
type told struct{ lines []Line }

func (t told) Lines() []Line { return t.lines }

// lineAudit is fakeAudit that also writes Lines as they are worded.
type lineAudit struct {
	fakeAudit
	mu    sync.Mutex
	words []string
}

func (a *lineAudit) Line(_ context.Context, by access.Caller, l Line) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.words = append(a.words, fmt.Sprintf("%s %s %d %s", by, l.Action, l.Status, l.Detail))
}

// agentTraffic is fakeTraffic that also records calls to an agent by id.
type agentTraffic struct {
	fakeTraffic
	mu  sync.Mutex
	ids []string
}

func (t *agentTraffic) Agent(_ context.Context, by access.Caller, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ids = append(t.ids, by.String()+" -> "+id)
}

// A Reported result's lines replace Send's own one: each written as it is
// worded, traffic for each that names an agent, and nothing at all when
// there are none (a call stopped at a wrong argument).
func TestSend_Reported(t *testing.T) {
	boom := errors.New("no such project")
	for _, c := range []struct {
		name    string
		lines   []Line
		err     error
		words   []string
		traffic []string
	}{
		{"one", []Line{{Action: "start agent", Status: 200, Detail: "claude n1", To: "n1"}}, nil,
			[]string{"desk-panel start agent 200 claude n1"}, []string{"desk-panel -> n1"}},
		{"failed", []Line{{Action: "start agent", Status: 400, Detail: " "}}, boom,
			[]string{"desk-panel start agent 400  "}, nil},
		{"several", []Line{{Action: "restart agent a1", Status: 202, Detail: "restarting"}, {Action: "restart agent a2", Status: 409, Detail: "skipped"}}, nil,
			[]string{"desk-panel restart agent a1 202 restarting", "desk-panel restart agent a2 409 skipped"}, nil},
		{"none", nil, boom, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, tr := &lineAudit{}, &agentTraffic{}
			b := New(nil, a, tr)
			Register(b, func(context.Context, lookQuery) (told, error) { return told{c.lines}, c.err })
			_, err := Send[lookQuery, told](context.Background(), b, lookQuery{Caller: board.Holding(access.View, access.Network)})
			if !errors.Is(err, c.err) {
				t.Errorf("err %v", err)
			}
			if !reflect.DeepEqual(a.words, c.words) || len(a.all()) != 0 {
				t.Errorf("lines %q, own %q", a.words, a.all())
			}
			if !reflect.DeepEqual(tr.ids, c.traffic) || len(tr.all()) != 0 {
				t.Errorf("traffic %q, own %q", tr.ids, tr.all())
			}
		})
	}
}

// A refusal, a panic and a missing handler are Send's own line, even for a
// command whose result words its lines: the handler never said anything.
func TestSend_ReportedRefusedOrBroken(t *testing.T) {
	a, tr := &lineAudit{}, &agentTraffic{}
	b := New(nil, a, tr)
	if _, err := Send[lookQuery, told](context.Background(), b, lookQuery{Caller: board.Holding(access.View, access.Network)}); !errors.Is(err, ErrNoHandler) {
		t.Fatalf("no handler: %v", err)
	}
	Register(b, func(_ context.Context, q lookQuery) (told, error) {
		if q.Caller.Name == "boom" {
			panic("boom")
		}
		return told{[]Line{{Action: "looked", Status: 200}}}, nil
	})
	if _, err := Send[lookQuery, told](context.Background(), b, lookQuery{Caller: board.Holding("", access.Network)}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("refused: %v", err)
	}
	bad := access.Caller{Kind: access.KindDevice, Name: "boom"}.Holding(access.View, access.Network)
	if _, err := Send[lookQuery, told](context.Background(), b, lookQuery{Caller: bad}); !errors.Is(err, ErrPanic) {
		t.Fatalf("panic: %v", err)
	}
	if len(a.words) != 0 || len(a.all()) != 3 || len(tr.ids)+len(tr.all()) != 0 {
		t.Errorf("lines %q, own %q, traffic %q %q", a.words, a.all(), tr.ids, tr.all())
	}
}

// An audit that can't write a worded line gets it as a command's line: its
// action and the handler's error.
func TestSend_ReportedPlainAudit(t *testing.T) {
	b, audit, _ := newBus(t)
	boom := errors.New("no such project")
	Register(b, func(context.Context, lookQuery) (told, error) {
		return told{[]Line{{Action: "create project", Status: 400, Detail: "garden"}}}, boom
	})
	_, _ = Send[lookQuery, told](context.Background(), b, lookQuery{Caller: board.Holding(access.View, access.Network)})
	if got := audit.all(); len(got) != 1 || got[0] != "desk-panel create project: no such project" {
		t.Errorf("%q", got)
	}
}

// A locked command whose result words its lines, sent while another action
// holds the agent: the wait gives up, the handler never runs, and the bus
// writes its own line for the give-up (the handler said nothing).
func TestSend_ReportedLockGiveUp(t *testing.T) {
	a, tr := &lineAudit{}, &agentTraffic{}
	b := New(nil, a, tr)
	ran := false
	Register(b, func(context.Context, pokeCommand) (told, error) {
		ran = true
		return told{[]Line{{Action: "poked", Status: 200, To: "a1"}}}, nil
	})
	release := b.Locks().Lock("a1")
	defer release()
	ctx := WithLockWait(context.Background(), 20*time.Millisecond)
	_, err := Send[pokeCommand, told](ctx, b, pokeCommand{AgentID: "a1", Caller: board.Holding(access.Act, access.Network)})
	if !errors.Is(err, apperrors.ErrAgentHeld) || ran {
		t.Fatalf("err %v, ran %v", err, ran)
	}
	if got := a.all(); len(got) != 1 || !strings.HasPrefix(got[0], "desk-panel POST /v1/agents/a1/poke: ") || len(a.words) != 0 {
		t.Errorf("own %q, worded %q", got, a.words)
	}
	if len(tr.ids)+len(tr.all()) != 0 {
		t.Errorf("traffic %q %q", tr.ids, tr.all())
	}
}
