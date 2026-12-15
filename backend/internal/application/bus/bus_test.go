package bus

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func newBus(t *testing.T) (*Bus, *fakeAudit, *fakeTraffic) {
	t.Helper()
	a, tr := &fakeAudit{}, &fakeTraffic{}
	return New(nil, a, tr), a, tr
}

func ok(_ context.Context, c pokeCommand) (string, error) { return "poked " + c.AgentID, nil }

// The caller's scope must cover what the command needs; a refusal says who
// and what, is audited, and the handler never runs.
func TestSend_Scope(t *testing.T) {
	for _, c := range []struct {
		have, need access.Scope
		ok         bool
	}{
		{access.View, access.Act, false}, {access.Act, access.Act, true}, {access.Admin, access.Act, true},
		{access.Act, access.Admin, false}, {access.Admin, access.Admin, true}, {"", access.View, false},
	} {
		b, audit, traffic := newBus(t)
		ran := false
		Register(b, func(_ context.Context, c pokeCommand) (string, error) { ran = true; return "", nil })
		by := board.Holding(c.have, access.Network)
		_, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by, need: c.need})
		if (err == nil) != c.ok || ran != c.ok {
			t.Errorf("%q for %q: err %v, ran %v", c.have, c.need, err, ran)
		}
		if c.ok {
			continue
		}
		if !errors.Is(err, apperrors.ErrForbidden) {
			t.Errorf("%q for %q: %v is not ErrForbidden", c.have, c.need, err)
		}
		want := "desk-panel may " + scopeName(c.have) + ", this needs " + string(c.need)
		if err.Error() != want {
			t.Errorf("refusal %q, want %q", err, want)
		}
		if got := audit.all(); len(got) != 1 || got[0] != "desk-panel POST /v1/agents/a1/poke: "+want {
			t.Errorf("audit %q", got)
		}
		if got := traffic.all(); len(got) != 0 {
			t.Errorf("traffic for a refusal: %q", got)
		}
	}
}

// A command marked Local runs only for a caller that came in on this
// computer; a Network one runs from either surface.
func TestSend_Surface(t *testing.T) {
	for _, c := range []struct {
		surface, via access.Surface
		ok           bool
	}{
		{access.Local, access.Local, true},
		{access.Local, access.Network, false},
		{access.Local, 0, false}, // a transport that says nothing is not this computer
		{access.Network, access.Network, true},
		{access.Network, access.Local, true},
	} {
		b, _, _ := newBus(t)
		Register(b, ok)
		by := here.Holding(access.Admin, c.via)
		_, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by, surface: c.surface})
		if (err == nil) != c.ok {
			t.Errorf("%s command from %s: %v", c.surface, c.via, err)
		}
		if !c.ok && (!errors.Is(err, apperrors.ErrLocalOnly) || err.Error() != "this works on this computer only") {
			t.Errorf("%s command from %s: %v", c.surface, c.via, err)
		}
	}
}

// One command per agent at a time, through the same locks the rest of the
// deck uses; another agent doesn't wait, and an Unlocked command doesn't.
func TestSend_OneAtATimePerAgent(t *testing.T) {
	locks := &agentlock.Locks{}
	b := New(locks, nil, nil)
	var inside atomic.Int32
	Register(b, func(_ context.Context, c pokeCommand) (string, error) {
		if n := inside.Add(1); n != 1 {
			t.Errorf("%d handlers at once", n)
		}
		time.Sleep(time.Millisecond)
		inside.Add(-1)
		return "", nil
	})
	Register(b, func(_ context.Context, c waveCommand) (string, error) { return "", nil })
	by := board.Holding(access.Act, access.Network)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by})
		}()
	}
	wg.Wait()

	unlock := locks.Lock("a1") // held elsewhere: the queue worker, a restart
	done := make(chan struct{})
	go func() {
		Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "b2", Caller: by})
		Send[waveCommand, string](context.Background(), b, waveCommand{pokeCommand{AgentID: "a1", Caller: by}})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("another agent, or an unlocked command, waited for a1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := Send[pokeCommand, string](ctx, b, pokeCommand{AgentID: "a1", Caller: by}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a command for a held agent: %v", err)
	}
	unlock()
}

// Every command leaves one audit line, done or failed; traffic only when
// it went through; Ask leaves neither.
func TestSend_AuditAndTraffic(t *testing.T) {
	b, audit, traffic := newBus(t)
	busy := errors.New("the agent is busy")
	Register(b, func(_ context.Context, c pokeCommand) (string, error) {
		if c.AgentID == "busy" {
			return "", busy
		}
		return "poked", nil
	})
	Register(b, func(_ context.Context, q lookQuery) (int, error) { return 3, nil })
	by := board.Holding(access.Act, access.Network)
	if r, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by}); err != nil || r != "poked" {
		t.Fatalf("%q %v", r, err)
	}
	if _, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "busy", Caller: by}); !errors.Is(err, busy) {
		t.Fatalf("%v", err)
	}
	if n, err := Ask[lookQuery, int](context.Background(), b, lookQuery{Caller: by}); err != nil || n != 3 {
		t.Fatalf("ask: %d %v", n, err)
	}
	want := []string{"desk-panel POST /v1/agents/a1/poke: <nil>", "desk-panel POST /v1/agents/busy/poke: the agent is busy"}
	if got := audit.all(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit %q", got)
	}
	if got := traffic.all(); !reflect.DeepEqual(got, []string{"desk-panel POST /v1/agents/a1/poke"}) {
		t.Errorf("traffic %q", got)
	}
}

// A query is refused like a command, and its refusal is audited, as every
// refusal is; a query that goes through writes no line.
func TestAsk_Refused(t *testing.T) {
	b, audit, traffic := newBus(t)
	Register(b, func(_ context.Context, q lookQuery) (int, error) { return 3, nil })
	if _, err := Ask[lookQuery, int](context.Background(), b, lookQuery{Caller: board}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("no scope: %v", err)
	}
	if got := audit.all(); len(got) != 1 || got[0] != "desk-panel GET /v1/look: desk-panel may nothing, this needs view" {
		t.Errorf("audit %q", got)
	}
	if got := traffic.all(); len(got) != 0 {
		t.Errorf("traffic for a refusal: %q", got)
	}
}

// A handler that panics fails its command, which is audited, and leaves
// the agent's lock free.
func TestSend_Panic(t *testing.T) {
	b, audit, _ := newBus(t)
	Register(b, func(_ context.Context, c pokeCommand) (string, error) { panic("made-up failure") })
	by := board.Holding(access.Act, access.Network)
	for i := 0; i < 2; i++ { // the second waits forever if the lock was kept
		done := make(chan error, 1)
		go func() {
			_, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by})
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrPanic) {
				t.Fatalf("%v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the lock stayed held after a panic")
		}
	}
	if got := audit.all(); len(got) != 2 || !strings.HasSuffix(got[0], ": "+ErrPanic.Error()) {
		t.Errorf("audit %q", got)
	}
}

// Wiring mistakes: no handler, two handlers.
func TestRegister(t *testing.T) {
	b, _, _ := newBus(t)
	by := board.Holding(access.Act, access.Network)
	if _, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by}); !errors.Is(err, ErrNoHandler) {
		t.Errorf("no handler: %v", err)
	}
	Register(b, ok)
	// The same message with another result type has no handler either.
	if _, err := Send[pokeCommand, int](context.Background(), b, pokeCommand{AgentID: "a1", Caller: by}); !errors.Is(err, ErrNoHandler) {
		t.Errorf("other result: %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a second handler was taken")
		}
	}()
	Register(b, ok)
}

// The bus lists what it runs, by name.
func TestMessages(t *testing.T) {
	b, _, _ := newBus(t)
	Register(b, func(_ context.Context, c waveCommand) (string, error) { return "", nil })
	Register(b, ok)
	Register(b, func(_ context.Context, q lookQuery) (int, error) { return 0, nil })
	var names []string
	for _, m := range b.Messages() {
		names = append(names, m.Name())
	}
	if want := []string{"GET /v1/look", "POST /v1/agents/{id}/poke", "POST /v1/agents/{id}/wave"}; !reflect.DeepEqual(names, want) {
		t.Errorf("%q", names)
	}
}

// The lock wait caps only the wait: the handler runs on the caller's own
// context, so a handler slower than the wait isn't cut.
func TestSend_LockWaitDoesntCutTheHandler(t *testing.T) {
	b, _, _ := newBus(t)
	Register(b, func(ctx context.Context, c pokeCommand) (string, error) {
		time.Sleep(40 * time.Millisecond)
		return "", ctx.Err()
	})
	by := board.Holding(access.Act, access.Network)
	ctx := WithLockWait(context.Background(), 5*time.Millisecond)
	if _, err := Send[pokeCommand, string](ctx, b, pokeCommand{AgentID: "a1", Caller: by}); err != nil {
		t.Errorf("the handler was cut: %v", err)
	}
}

// A command naming two agents writes its own action: its audit line and
// traffic name both, and it takes no agent's lock.
func TestSend_ActedWritesItsOwnAction(t *testing.T) {
	b, audit, traffic := newBus(t)
	Register(b, func(_ context.Context, c pairCommand) (string, error) { return "", nil })
	release := b.Locks().Lock("a1")
	defer release()
	by := board.Holding(access.Admin, access.Network)
	if _, err := Send[pairCommand, string](context.Background(), b, pairCommand{A: "a1", B: "b2", Caller: by}); err != nil {
		t.Fatal(err)
	}
	if got := audit.all(); len(got) != 1 || got[0] != "desk-panel PUT /v1/pairs/a1/b2: <nil>" {
		t.Errorf("audit %q", got)
	}
	if got := traffic.all(); len(got) != 1 || got[0] != "desk-panel PUT /v1/pairs/a1/b2" {
		t.Errorf("traffic %q", got)
	}
}
