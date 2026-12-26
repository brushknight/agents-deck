package queue

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	queuefile "github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// terminal is a fake terminal: it records what is typed, and refuses a
// prompt for an agent that isn't idle, as the daemon does.
type terminal struct {
	mu    sync.Mutex
	st    *store.Store
	typed []string
	locks agentlock.Locks
}

func (f *terminal) Prompt(id, text string, interrupt bool) error {
	return f.PromptHeld(id, text, interrupt)
}

func (f *terminal) PromptHeld(id, text string, interrupt bool) error {
	e, ok := f.st.Get(id)
	switch {
	case !ok:
		return apperrors.ErrAgentNotFound
	case e.A.Status == model.Running && !interrupt:
		return apperrors.ErrAgentBusy
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed = append(f.typed, fmt.Sprintf("%s %q %v", id, text, interrupt))
	return nil
}

func (f *terminal) Type(id, text string) error { return f.TypeHeld(id, text) }
func (f *terminal) TypeHeld(id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed = append(f.typed, fmt.Sprintf("%s %q ahead", id, text))
	return nil
}
func (f *terminal) Locks() *agentlock.Locks { return &f.locks }

func (f *terminal) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.typed...)
}

var (
	web   = access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
	turns = Timing{Tick: time.Second, TurnWait: time.Minute, Retry: 30 * time.Second, Gone: 10 * time.Minute}
)

// deck is the service over a store with one idle Claude agent, a queue
// file, a fake terminal and a stepped clock.
type deck struct {
	s    *Service
	st   *store.Store
	q    *queuefile.Queue
	term *terminal
	now  time.Time
	p    Parts
}

func newDeck(t *testing.T) *deck {
	t.Helper()
	d := &deck{st: store.New(nil, "test", "0"), q: queuefile.Open(filepath.Join(t.TempDir(), "q.json"), filestore.JSON{}),
		now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	d.st.Add(&sessions.Entry{A: model.Agent{ID: "a1", Tool: "claude", Status: model.Running}})
	idle(d.st, "a1")
	d.term = &terminal{st: d.st}
	d.p = Parts{Queue: d.q, Store: d.st, Prompts: d.term, Typer: d.term, Locks: d.term.Locks(), Timing: turns,
		Now: func() time.Time { return d.now }}
	d.s = New(&Marks{}, func() Parts { return d.p })
	return d
}

func (d *deck) step(by time.Duration) { d.now = d.now.Add(by); d.s.Deliver(d.now) }

func (d *deck) send(t *testing.T, mode prompt.SendMode, text string) (Sent, error) {
	t.Helper()
	return d.s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: text, Mode: mode, Caller: web})
}

func idle(st *store.Store, id string) {
	time.Sleep(2 * time.Millisecond) // statusSince must move
	st.Update(id, func(e *sessions.Entry) bool { e.SetStatus(model.Idle); return true })
}

// turn runs one turn in the agent.
func turn(st *store.Store, id string) {
	st.Update(id, func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
	idle(st, id)
}

// Each mode reaches the terminal the way it should, with the lock left to
// the caller; what this deck can't do says so.
func TestPrompt_Modes(t *testing.T) {
	d := newDeck(t)
	for _, m := range []prompt.SendMode{prompt.Now, prompt.Interrupt, prompt.Type} {
		if _, err := d.send(t, m, string(m)); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	if got, want := d.term.got(), []string{`a1 "now" false`, `a1 "interrupt" true`, `a1 "type" ahead`}; !reflect.DeepEqual(got, want) {
		t.Errorf("typed %q", got)
	}
	for name, c := range map[string]struct {
		p    Parts
		mode prompt.SendMode
		want error
	}{
		"no prompter":  {Parts{Store: d.st}, prompt.Now, apperrors.ErrNoPrompts},
		"no typer":     {Parts{Store: d.st, Prompts: d.term}, prompt.Type, apperrors.ErrNoTypeAhead},
		"no queue":     {Parts{Store: d.st, Prompts: d.term}, prompt.Queue, apperrors.ErrNoQueue},
		"nobody":       {d.p, prompt.Now, apperrors.ErrAgentNotFound},
		"nobody, kept": {d.p, prompt.Queue, apperrors.ErrAgentNotFound},
	} {
		s := New(&Marks{}, func() Parts { return c.p })
		id := "a1"
		if c.want == apperrors.ErrAgentNotFound {
			id = "zz"
		}
		if _, err := s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: id, Text: "x", Mode: c.mode, Caller: web}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Two prompts queued to an idle agent at nearly the same moment: the first
// goes in at once, the second waits for the first one's turn instead of
// being typed in on top of it.
func TestQueue_TwoQuickPrompts(t *testing.T) {
	d := newDeck(t)
	if s, err := d.send(t, prompt.Queue, "one"); err != nil || !s.Now {
		t.Fatalf("first: %+v %v", s, err)
	}
	if s, err := d.send(t, prompt.Queue, "two"); err != nil || !s.Queued || s.Position != 1 {
		t.Fatalf("second: %+v %v", s, err)
	}
	d.step(time.Second) // the agent is still idle: its turn hasn't started
	if got := d.term.got(); len(got) != 1 {
		t.Fatalf("typed %q", got)
	}
	turn(d.st, "a1")
	d.step(time.Second)
	if got := d.term.got(); !reflect.DeepEqual(got, []string{`a1 "one" false`, `a1 "two" false`}) {
		t.Errorf("after the turn: %q", got)
	}
}

// A prompt typed in at once that starts no turn holds nothing: after the
// turn wait the queue goes on, and nothing is put back.
func TestQueue_DirectPromptThatStartsNoTurn(t *testing.T) {
	d := newDeck(t)
	if s, err := d.send(t, prompt.Queue, "one"); err != nil || !s.Now {
		t.Fatalf("%+v %v", s, err)
	}
	d.step(turns.TurnWait + time.Second)
	if d.s.m.InFlight("a1") || d.s.m.HeldWhy("a1") != "" || d.q.Count("a1") != 0 || len(d.q.Sent()) != 0 {
		t.Fatalf("in flight %v, held %q, waiting %d", d.s.m.InFlight("a1"), d.s.m.HeldWhy("a1"), d.q.Count("a1"))
	}
	if s, err := d.send(t, prompt.Queue, "two"); err != nil || !s.Now {
		t.Errorf("the next one: %+v %v", s, err)
	}
}

// An agent that left and came back loses its "off the deck since" mark, so
// leaving again starts the clock afresh (W04).
func TestQueue_MissingMarkClearedWhenBack(t *testing.T) {
	d := newDeck(t)
	d.st.Update("a1", func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
	d.q.Add("a1", "later", "web", false)
	e, _ := d.st.Get("a1")
	d.st.Remove("a1")
	d.step(time.Second) // off the deck: noted
	d.st.Add(&e)
	d.step(turns.Gone - 2*time.Second) // back
	d.st.Remove("a1")
	d.step(2 * time.Second) // off again: more than Gone after it first left
	if d.q.Count("a1") != 1 {
		t.Errorf("the queue went %v after the agent left again", turns.Gone)
	}
}

// A prompt that started no turn holds the queue from the agent's status
// time then, so the turn that follows lifts it (W09).
func TestQueue_NotTakenHoldKeepsTheStatusTime(t *testing.T) {
	d := newDeck(t)
	d.q.Add("a1", "one", "web", false)
	d.step(time.Second) // typed in
	d.step(turns.TurnWait + time.Second)
	if d.s.m.HeldWhy("a1") != HeldNotTaken || d.q.Count("a1") != 1 {
		t.Fatalf("held %q, waiting %d", d.s.m.HeldWhy("a1"), d.q.Count("a1"))
	}
	turn(d.st, "a1") // you answer the question it went to
	d.step(time.Second)
	if got := d.term.got(); len(got) != 2 || d.s.m.HeldWhy("a1") != "" {
		t.Errorf("after the turn: typed %q, held %q", got, d.s.m.HeldWhy("a1"))
	}
}

// Cancel and List: a prompt that isn't there, no queue here, an agent
// that isn't there, and the text listed redacted.
func TestQueue_CancelAndList(t *testing.T) {
	d := newDeck(t)
	it, _, _ := d.q.Add("a1", "token sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789", "web", false)
	l, err := d.s.List(context.Background(), queuelist.QueueListQuery{AgentID: "a1", Caller: web})
	if err != nil || len(l) != 1 || l[0].ID != it.ID || l[0].Text == it.Text {
		t.Errorf("list %+v %v", l, err)
	}
	if _, err := d.s.List(context.Background(), queuelist.QueueListQuery{AgentID: "zz", Caller: web}); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("list nobody: %v", err)
	}
	cancel := func(s *Service, qid string) error {
		_, err := s.Cancel(context.Background(), queuecancel.QueueCancelCommand{AgentID: "a1", QueueID: qid, Caller: web})
		return err
	}
	if err := cancel(d.s, it.ID); err != nil || d.q.Count("a1") != 0 {
		t.Errorf("cancel: %v", err)
	}
	if err := cancel(d.s, it.ID); !errors.Is(err, apperrors.ErrNoQueued) {
		t.Errorf("cancel again: %v", err)
	}
	none := New(&Marks{}, func() Parts { return Parts{Store: d.st} })
	if err := cancel(none, it.ID); !errors.Is(err, apperrors.ErrNoQueueHere) {
		t.Errorf("no queue: %v", err)
	}
}

// A queued prompt is typed in under the agent's lock: while another action
// holds the agent, the queue waits for it.
func TestQueue_TypesUnderTheLock(t *testing.T) {
	d := newDeck(t)
	d.q.Add("a1", "one", "web", false)
	unlock := d.term.locks.Lock("a1")
	done := make(chan struct{})
	go func() { d.s.Deliver(d.now.Add(time.Second)); close(done) }()
	select {
	case <-done:
		t.Fatal("typed in while the agent was held")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	<-done
	if got := d.term.got(); len(got) != 1 {
		t.Errorf("typed %q", got)
	}
}

// N2: the agent stays idle until the turn of a prompt typed in just before
// starts, so a now prompt right after it is refused as busy, rather than
// typed in on top of it; once that turn ran, now goes in again. A prompt
// typed in by now counts the same for the next queue or now prompt.
func TestPrompt_NowWaitsForThePromptTypedJustBefore(t *testing.T) {
	d := newDeck(t)
	if s, err := d.send(t, prompt.Queue, "A"); err != nil || !s.Now {
		t.Fatalf("queue A: %+v, %v", s, err)
	}
	_, err := d.send(t, prompt.Now, "B")
	if !errors.Is(err, apperrors.ErrAgentBusy) || !errors.Is(err, apperrors.ErrPromptInFlight) {
		t.Fatalf("now right after a prompt typed in: %v, want busy (in flight)", err)
	}
	turn(d.st, "a1")
	d.step(time.Second)
	if _, err := d.send(t, prompt.Now, "C"); err != nil {
		t.Fatalf("now after the turn ran: %v", err)
	}
	if _, err := d.send(t, prompt.Now, "D"); !errors.Is(err, apperrors.ErrPromptInFlight) {
		t.Errorf("now right after a now: %v, want busy (in flight)", err)
	}
	if s, err := d.send(t, prompt.Queue, "E"); err != nil || !s.Queued {
		t.Errorf("queue right after a now: %+v, %v, want queued", s, err)
	}
	if got, want := d.term.got(), []string{`a1 "A" false`, `a1 "C" false`}; !reflect.DeepEqual(got, want) {
		t.Errorf("typed %q, want %q", got, want)
	}

	// A now prompt that starts no turn doesn't hold the next for good: after
	// the turn wait, now goes in again.
	d = newDeck(t)
	if _, err := d.send(t, prompt.Now, "X"); err != nil {
		t.Fatal(err)
	}
	d.step(2 * time.Minute)
	if _, err := d.send(t, prompt.Now, "Y"); err != nil {
		t.Errorf("now after a prompt that started no turn: %v", err)
	}
}

// Agents whose turns the deck can't see take a now prompt at any time.
func TestPrompt_NowIntoAnAgentWhoseTurnsTheDeckCantSee(t *testing.T) {
	d := newDeck(t)
	d.st.Update("a1", func(e *sessions.Entry) bool { e.A.Tool = "codex"; return true })
	if _, err := d.send(t, prompt.Queue, "A"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.send(t, prompt.Now, "B"); err != nil {
		t.Errorf("now into codex after a prompt: %v", err)
	}
}

// hangingTerm is the fake terminal while tmux doesn't answer: typing hangs
// until the deck's time limit kills the helper, and fails.
type hangingTerm struct {
	*terminal
	mu      sync.Mutex
	hanging bool
}

func (f *hangingTerm) hang(on bool) { f.mu.Lock(); f.hanging = on; f.mu.Unlock() }

func (f *hangingTerm) PromptHeld(id, text string, interrupt bool) error {
	f.mu.Lock()
	h := f.hanging
	f.mu.Unlock()
	if h {
		time.Sleep(20 * time.Millisecond) // the time limit
		return errors.New("signal: killed")
	}
	return f.terminal.PromptHeld(id, text, interrupt)
}

func (f *hangingTerm) Prompt(id, text string, interrupt bool) error {
	return f.PromptHeld(id, text, interrupt)
}

// N3: a queue-mode prompt to an idle agent that can't be typed in at once
// because tmux doesn't answer is kept in the queue, and the caller hears it
// was queued; the queue tries again after a while and types it in once tmux
// answers. Typing into an agent that has exited still fails.
func TestEnqueue_KeepsAPromptTmuxDidNotTake(t *testing.T) {
	d := newDeck(t)
	ht := &hangingTerm{terminal: d.term, hanging: true}
	d.p.Prompts = ht
	s, err := d.send(t, prompt.Queue, "while tmux hangs")
	if err != nil || !s.Queued || s.ID == "" || s.Position != 1 {
		t.Fatalf("queue while tmux hangs: %+v, %v, want queued", s, err)
	}
	if d.q.Count("a1") != 1 {
		t.Fatalf("queued %d, want 1", d.q.Count("a1"))
	}
	d.step(time.Second) // too soon: no new try yet
	ht.hang(false)
	d.step(time.Second)
	if got := d.term.got(); len(got) != 0 {
		t.Fatalf("tried again at once: %q", got)
	}
	d.step(turns.Retry)
	if got := d.term.got(); len(got) != 1 || got[0] != `a1 "while tmux hangs" false` || d.q.Count("a1") != 0 {
		t.Fatalf("after tmux answers: typed %q, %d queued", got, d.q.Count("a1"))
	}

	d.p.Prompts = exitedTerm{d.term}
	turn(d.st, "a1")
	d.step(time.Second)
	if _, err := d.send(t, prompt.Queue, "x"); !errors.Is(err, apperrors.ErrAgentExited) {
		t.Errorf("into an agent that exited: %v", err)
	}
}

// exitedTerm refuses every prompt: the agent has exited.
type exitedTerm struct{ *terminal }

func (exitedTerm) Prompt(string, string, bool) error     { return apperrors.ErrAgentExited }
func (exitedTerm) PromptHeld(string, string, bool) error { return apperrors.ErrAgentExited }

// slowTerm types slowly, so two prompts sent together overlap.
type slowTerm struct{ *terminal }

func (f slowTerm) Prompt(id, text string, interrupt bool) error {
	return f.PromptHeld(id, text, interrupt)
}

func (f slowTerm) PromptHeld(id, text string, interrupt bool) error {
	time.Sleep(20 * time.Millisecond)
	return f.terminal.PromptHeld(id, text, interrupt)
}

// Two now prompts sent together to an idle agent: one is typed in, the
// other is refused as in flight, with the bus's agent locks and without
// them (the Prompter locks by itself).
func TestPrompt_TwoNowPromptsTogether(t *testing.T) {
	for _, withLocks := range []bool{true, false} {
		d := newDeck(t)
		d.p.Prompts = slowTerm{d.term}
		if !withLocks {
			d.p.Locks = nil
		}
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = d.send(t, prompt.Now, fmt.Sprint("now ", i))
			}()
		}
		wg.Wait()
		inFlight := 0
		for _, err := range errs {
			if errors.Is(err, apperrors.ErrPromptInFlight) {
				inFlight++
			} else if err != nil {
				t.Errorf("locks %v: %v", withLocks, err)
			}
		}
		if got := d.term.got(); len(got) != 1 || inFlight != 1 {
			t.Errorf("locks %v: typed %q, %d refused as in flight; want one typed, one refused", withLocks, got, inFlight)
		}
	}
}
