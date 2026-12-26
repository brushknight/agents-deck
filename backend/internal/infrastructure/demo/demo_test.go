package demo

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A still fleet keeps each agent's last activity the same time ago, however
// much time passes; an agent the fixture gives no time keeps none.
func TestHoldStill(t *testing.T) {
	st := store.New(nil, "test host", "0.0.0")
	d, err := Load(st)
	if err != nil {
		t.Fatal(err)
	}
	d.Still = true
	t1 := time.Now().UTC().Add(10 * time.Minute)
	d.Now = func() time.Time { return t1 }
	d.Tick()
	first := map[string]time.Time{}
	for _, e := range st.Entries() {
		first[e.A.ID] = e.A.LastActive
	}
	t2 := t1.Add(3 * time.Hour)
	d.Now = func() time.Time { return t2 }
	d.Tick()
	known := 0
	for _, e := range st.Entries() {
		was := first[e.A.ID]
		switch {
		case was.IsZero():
			if !e.A.LastActive.IsZero() {
				t.Errorf("%s: last active %s, want none", e.A.ID, e.A.LastActive)
			}
		case !e.A.LastActive.Equal(was.Add(t2.Sub(t1))):
			t.Errorf("%s: last active %s, want %s", e.A.ID, e.A.LastActive, was.Add(t2.Sub(t1)))
		default:
			known++
		}
	}
	if known != 12 {
		t.Errorf("%d agents with a time ago, want the fixture's 12", known)
	}
}

// The demo fleet has the "Needs you" grid too: the agents that need you, in
// the order the fixture lists them.
func TestDemoNeedsYouGrid(t *testing.T) {
	st := store.New(nil, "test host", "0.0.0")
	if _, err := Load(st); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"k3f9a2": 1, "h0m3l4": 2, "d0cs1t": 3, "t3st5a": 4, "k8sn0d": 5, "4uthfl": 6, "plug1n": 7, "fw0t4x": 8}
	for _, a := range deck.New(st).Snapshot().Agents {
		if a.AttentionSlot != want[a.ID] {
			t.Errorf("%s (%s): attentionSlot %d, want %d", a.ID, a.Status, a.AttentionSlot, want[a.ID])
		}
	}
}

// The demo takes prompts by the deck's rule (domain/agent).
func TestDemoPromptRule(t *testing.T) {
	st := store.New(nil, "test host", "0.0.0")
	for _, e := range []*sessions.Entry{
		{A: model.Agent{ID: "st4rt1", Tool: "claude", Status: model.Starting}},
		{A: model.Agent{ID: "w0rk1n", Tool: "claude", Status: model.Running}},
		{A: model.Agent{ID: "byh4nd", Tool: "claude", Status: model.Idle, External: true}},
	} {
		st.Add(e)
	}
	d := &Demo{St: st}
	for _, c := range []struct {
		id    string
		ahead bool
		err   error
	}{
		{"st4rt1", false, apperrors.ErrAgentStarting},
		{"byh4nd", false, apperrors.ErrReadOnly},
		{"byh4nd", true, apperrors.ErrReadOnly},
		{"w0rk1n", true, nil},
	} {
		send := func() error { return d.Prompt(c.id, "run the tests", false) }
		if c.ahead {
			send = func() error { return d.Type(c.id, "run the tests") }
		}
		if err := send(); !errors.Is(err, c.err) || (err == nil) != (c.err == nil) {
			t.Errorf("%s (ahead %v): %v, want %v", c.id, c.ahead, err, c.err)
		}
	}
	if e, _ := st.Get("w0rk1n"); e.A.Status != model.Running || e.A.LastPrompt != "run the tests" {
		t.Errorf("typed ahead: %s, last prompt %q; want running, the prompt", e.A.Status, e.A.LastPrompt)
	}
}

// Two prompts at once to one idle agent: one takes it, the other finds it
// busy.
func TestTwoPromptsAtOnceOneTakes(t *testing.T) {
	const n = 4
	for range 3000 {
		d := &Demo{St: store.New(nil, "test", "0")}
		d.St.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
		errs := make(chan error, n)
		var ready, gate sync.WaitGroup
		ready.Add(n)
		gate.Add(1)
		for i := range n {
			go func() {
				ready.Done()
				gate.Wait() // all start together
				errs <- d.Prompt("k3f9a2", fmt.Sprint("p", i), false)
			}()
		}
		ready.Wait()
		gate.Done()
		ok := 0
		for range n {
			if <-errs == nil {
				ok++
			}
		}
		if ok != 1 {
			t.Fatalf("%d of %d prompts taken", ok, n)
		}
	}
}

// An interrupt stops a demo agent where it is (idle, its subagents gone);
// an id the demo doesn't have is not found, as on the live deck.
func TestDemoInterrupt(t *testing.T) {
	st := store.New(nil, "test host", "0.0.0")
	d, err := Load(st)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range deck.New(st).Snapshot().Agents {
		if a.Status != model.Running && a.Status != model.Waiting {
			continue
		}
		n++
		if err := d.Interrupt(a.ID); err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		if e, _ := st.Get(a.ID); e.A.Status != model.Idle || len(e.A.Subagents) != 0 {
			t.Errorf("%s after interrupt: %s, %d subagents", a.ID, e.A.Status, len(e.A.Subagents))
		}
	}
	if n == 0 {
		t.Fatal("the fixture has no working or asking agent")
	}
	if err := d.Interrupt("nobody"); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("no such agent: %v", err)
	}
}
