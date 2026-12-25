package queue

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	queuefile "github.com/brushknight/agents-deck/backend/internal/application/queue"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// readyWith is a new agent: WaitReady runs f (the agent gets ready, the
// queue worker may run), then answers err.
type readyWith struct {
	f   func()
	err error
}

func (r readyWith) WaitReady(string, time.Duration) error {
	if r.f != nil {
		r.f()
	}
	return r.err
}

// firstWays is how a start sends its first prompt through this service.
func (d *deck) firstWays(text string) (agentsvc.FirstSend, agentsvc.FirstQueue) {
	cmd := func(mode prompt.SendMode, keep bool) (string, error) {
		sent, err := d.s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: text, Mode: mode, Keep: keep, Caller: web})
		return sent.ID, err
	}
	return func(m prompt.SendMode) (string, error) { return cmd(m, false) },
		agentsvc.FirstQueue{
			Keep: func() (string, error) { return cmd(prompt.Queue, true) },
			TakeBack: func(qid string) (bool, error) {
				_, err := d.s.Cancel(context.Background(), queuecancel.QueueCancelCommand{AgentID: "a1", QueueID: qid, Caller: web})
				if errors.Is(err, apperrors.ErrNoQueued) {
					return false, nil
				}
				return err == nil, err
			},
		}
}

// starting puts the deck's agent back to starting, as a new agent is.
func (d *deck) starting() {
	d.st.Update("a1", func(e *sessions.Entry) bool { e.SetStatus(model.Starting); return true })
}

// A kept prompt waits in the queue even for an idle agent: a new agent
// that shows idle before its screen is drawn (a tool the deck can't follow)
// doesn't get it typed into nothing.
func TestKeepIsNotTypedAtOnce(t *testing.T) {
	d := newDeck(t)
	sent, err := d.s.Prompt(context.Background(), agentprompt.AgentPromptCommand{AgentID: "a1", Text: "Made-up task.", Mode: prompt.Queue, Keep: true, Caller: web})
	if err != nil || !sent.Queued || sent.ID == "" {
		t.Fatalf("keep: %+v %v", sent, err)
	}
	if got := d.term.got(); len(got) != 0 {
		t.Fatalf("typed at once: %q", got)
	}
	if n := d.q.Count("a1"); n != 1 {
		t.Fatalf("queue holds %d", n)
	}
}

// A normal start: the first prompt goes in exactly once, whether it is
// typed in at once or the queue worker gets it first.
func TestFirstPromptGoesInOnce(t *testing.T) {
	for _, worker := range []bool{false, true} {
		d := newDeck(t)
		d.starting()
		send, q := d.firstWays("Made-up task.")
		ready := readyWith{f: func() {
			if n := d.q.Count("a1"); n != 1 {
				t.Errorf("worker %v: while it starts the queue holds %d", worker, n)
			}
			idle(d.st, "a1")
			if worker {
				d.step(time.Second) // the queue worker sees it idle first
			}
		}}
		f, err := agentsvc.SendFirst(ready, "a1", send, q)
		if err != nil || !f.Prompted {
			t.Fatalf("worker %v: %+v %v", worker, f, err)
		}
		for range 3 {
			turn(d.st, "a1")
			d.step(2 * time.Minute)
		}
		if got, want := d.term.got(), []string{`a1 "Made-up task." false`}; !reflect.DeepEqual(got, want) {
			t.Errorf("worker %v: typed %q, want once", worker, got)
		}
		if n := d.q.Count("a1"); n != 0 {
			t.Errorf("worker %v: %d left in the queue", worker, n)
		}
	}
}

// The deck restarts while a new agent gets ready: the first prompt is in
// the queue file, and the next deck types it in once, when the agent is
// idle.
func TestFirstPromptSurvivesARestart(t *testing.T) {
	d := newDeck(t)
	d.starting()
	send, q := d.firstWays("Made-up task.")
	stopped := errors.New("the deck stopped")
	ready := readyWith{f: func() {
		// The deck stops here: nothing after WaitReady runs. The next deck
		// opens the same queue file, with no marks.
		d.q = queuefile.Open(d.q.Path, filestore.JSON{})
		d.p.Queue = d.q
		d.s = New(&Marks{}, func() Parts { return d.p })
		panic(stopped)
	}}
	func() {
		defer func() {
			if r := recover(); r != stopped {
				panic(r)
			}
		}()
		agentsvc.SendFirst(ready, "a1", send, q)
	}()
	if got := d.term.got(); len(got) != 0 {
		t.Fatalf("typed before the restart: %q", got)
	}
	d.step(time.Second) // still starting: it waits
	if got := d.term.got(); len(got) != 0 {
		t.Fatalf("typed while starting: %q", got)
	}
	idle(d.st, "a1")
	d.step(time.Second)
	for range 3 {
		turn(d.st, "a1")
		d.step(2 * time.Minute)
	}
	if got, want := d.term.got(), []string{`a1 "Made-up task." false`}; !reflect.DeepEqual(got, want) {
		t.Errorf("typed %q, want once", got)
	}
	if n := d.q.Count("a1"); n != 0 {
		t.Errorf("%d left in the queue", n)
	}
}
