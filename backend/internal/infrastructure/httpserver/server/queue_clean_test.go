package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// cleanCtl is turnCtl that can also type into an emptied input line
// (CleanPrompter, CleanHeldPrompter), and can fail the next prompt part
// way. Like the daemon, PromptClean takes the agent's lock itself and
// PromptCleanHeld needs it held: a call that would wait on the worker's own
// lock is noted, not typed.
type cleanCtl struct {
	*turnCtl
	locks *agentlock.Locks // the bus's, shared with the queue worker
	how   []string         // "plain" or "clean", per prompt typed
	lines []int            // the lines emptied, per clean prompt
	fail  error            // the next prompt fails with it
}

// held says whether someone holds id's lock now (it tries for 1 ms).
func (c *cleanCtl) held(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	unlock, err := c.locks.LockContext(ctx, id)
	if err != nil {
		return true
	}
	unlock()
	return false
}

func (c *cleanCtl) Prompt(id, text string, interrupt bool) error {
	if err := c.failing(); err != nil {
		return err
	}
	c.how = append(c.how, "plain")
	return c.turnCtl.Prompt(id, text, interrupt)
}

func (c *cleanCtl) PromptClean(id, text string, lines int) error {
	if c.held(id) {
		// The daemon would wait here on the lock its caller holds.
		c.how = append(c.how, "clean, waiting on a held lock")
		return nil
	}
	return c.typeClean(id, text, lines)
}

func (c *cleanCtl) PromptCleanHeld(id, text string, lines int) error {
	if !c.held(id) {
		c.how = append(c.how, "clean without the lock")
		return nil
	}
	return c.typeClean(id, text, lines)
}

func (c *cleanCtl) typeClean(id, text string, lines int) error {
	if err := c.failing(); err != nil {
		return err
	}
	c.how = append(c.how, "clean")
	c.lines = append(c.lines, lines)
	return c.turnCtl.Prompt(id, text, false)
}

func (c *cleanCtl) failing() error {
	err := c.fail
	c.fail = nil
	return err
}

func withClean(s *Server, ctl *turnCtl) *cleanCtl {
	c := &cleanCtl{turnCtl: ctl}
	s.Ctl = c
	c.locks = s.Commands().Locks()
	return c
}

// A prompt put back at the start (the deck stopped between the mark and
// Enter) is typed into an emptied line; the next one as usual.
func TestQueuePutBackAfterAStopTypesClean(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "first", "web", false)
	s1.Queue.Add("k3f9a2", "second", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.Store.Flush()
	it, _ := s1.Queue.Next("k3f9a2")
	s1.Queue.Send(it.ID, time.Now())

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	c := withClean(s2, ctl2)
	now := time.Now()
	s2.deliver(now) // the start: put back, held
	turn(s2.Store)  // the hold lifts
	s2.deliver(now.Add(time.Second))
	finish(s2.Store, "k3f9a2")
	s2.deliver(now.Add(2 * time.Second))
	if got := sentTexts(ctl2); len(got) != 2 || got[0] != `k3f9a2 "first" false` || got[1] != `k3f9a2 "second" false` {
		t.Fatalf("typed %v", got)
	}
	if len(c.how) != 2 || c.how[0] != "clean" || c.how[1] != "plain" {
		t.Errorf("typed as %v, want the put-back one clean", c.how)
	}
}

// partly: typing failed after the paste, before Enter.
var partly = apperrors.TypedPartly(errors.New("tmux: no such session"))

// A prompt whose typing failed part way is typed into an emptied line the
// next time; one the agent was too busy for is not (nothing was typed).
func TestQueueFailedSendTypesClean(t *testing.T) {
	old := queueRetry
	queueRetry = time.Millisecond
	t.Cleanup(func() { queueRetry = old })
	s, ctl, _ := newQueueServer(t, t.TempDir()+"/prompt-queue.json")
	c := withClean(s, ctl)
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	s.Queue.Add("k3f9a2", "first", "web", false)

	c.fail = partly
	now := time.Now()
	s.deliver(now)
	if s.Queue.Count("k3f9a2") != 1 || len(c.how) != 0 {
		t.Fatalf("after the failure: waiting %d, typed %v", s.Queue.Count("k3f9a2"), c.how)
	}
	s.deliver(now.Add(time.Second))
	if len(c.how) != 1 || c.how[0] != "clean" {
		t.Fatalf("typed as %v, want clean", c.how)
	}

	// Busy in between: put back, nothing typed, so the next try is plain.
	finish(s.Store, "k3f9a2")
	s.Queue.Add("k3f9a2", "second", "web", false)
	c.fail = apperrors.ErrAgentBusy
	s.deliver(now.Add(2 * time.Second)) // the first one's turn ended: done; "second" meets busy
	if c.fail != nil || len(c.how) != 1 || s.Queue.Count("k3f9a2") != 1 {
		t.Fatalf("busy not met: fail %v, typed %v, waiting %d", c.fail, c.how, s.Queue.Count("k3f9a2"))
	}
	s.deliver(now.Add(3 * time.Second))
	if got := sentTexts(ctl); len(got) != 2 || got[1] != `k3f9a2 "second" false` {
		t.Fatalf("typed %v", got)
	}
	if len(c.how) != 2 || c.how[1] != "plain" {
		t.Errorf("after busy: typed as %v, want plain", c.how)
	}
}

// A prompt that started no turn comes back without a clean line: Enter was
// pressed, so the box is empty.
func TestQueueNotTakenTypesPlain(t *testing.T) {
	s, ctl, _ := newQueueServer(t, t.TempDir()+"/prompt-queue.json")
	c := withClean(s, ctl)
	ctl.noTurn = true
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	s.Queue.Add("k3f9a2", "first", "web", false)
	now := time.Now()
	s.deliver(now)
	s.deliver(now.Add(queueTurnWait + time.Second)) // not taken: back, held
	ctl.noTurn = false
	turn(s.Store) // the hold lifts
	s.deliver(now.Add(queueTurnWait + 2*time.Second))
	if len(c.how) != 2 || c.how[0] != "plain" || c.how[1] != "plain" {
		t.Errorf("typed as %v, want plain twice", c.how)
	}
}

// The mark goes once the prompt is typed clean: if it then starts no turn
// and comes back, Enter was pressed, so it is typed plain.
func TestQueueCleanOnce(t *testing.T) {
	old := queueRetry
	queueRetry = time.Millisecond
	t.Cleanup(func() { queueRetry = old })
	s, ctl, _ := newQueueServer(t, t.TempDir()+"/prompt-queue.json")
	c := withClean(s, ctl)
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	s.Queue.Add("k3f9a2", "first", "web", false)
	c.fail = partly
	now := time.Now()
	s.deliver(now)
	ctl.noTurn = true
	s.deliver(now.Add(time.Second))                   // typed clean, starts no turn
	s.deliver(now.Add(queueTurnWait + 2*time.Second)) // not taken: back, held
	ctl.noTurn = false
	turn(s.Store)
	s.deliver(now.Add(queueTurnWait + 3*time.Second))
	if len(c.how) != 2 || c.how[0] != "clean" || c.how[1] != "plain" {
		t.Errorf("typed as %v, want clean then plain", c.how)
	}
}

// putBackAfterAStop: a deck that stopped while it typed "first" (two
// lines) in, started again: "first" is back in the queue, held.
func putBackAfterAStop(t *testing.T) (*Server, *turnCtl, *cleanCtl, time.Time) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "first\nline two", "web", false)
	s1.Queue.Add("k3f9a2", "second", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.Store.Flush()
	it, _ := s1.Queue.Next("k3f9a2")
	s1.Queue.Send(it.ID, time.Now())

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	c := withClean(s2, ctl2)
	now := time.Now()
	s2.deliver(now) // the start: put back, held
	return s2, ctl2, c, now
}

// A prompt queued in front of the put-back one is typed first, into the
// emptied box: the mark is the agent's, not the prompt's.
func TestQueueFrontAfterAPutBackTypesClean(t *testing.T) {
	s, ctl, c, now := putBackAfterAStop(t)
	s.Queue.Add("k3f9a2", "urgent", "web", true)
	turn(s.Store) // the hold lifts
	s.deliver(now.Add(time.Second))
	finish(s.Store, "k3f9a2")
	s.deliver(now.Add(2 * time.Second))
	got := sentTexts(ctl)
	if len(got) != 2 || got[0] != `k3f9a2 "urgent" false` || got[1] != `k3f9a2 "first\nline two" false` {
		t.Fatalf("typed %v", got)
	}
	if len(c.how) != 2 || c.how[0] != "clean" || c.how[1] != "plain" || c.lines[0] != 2 {
		t.Errorf("typed as %v, lines %v, want urgent clean over 2 lines, then plain", c.how, c.lines)
	}
}

// Cancelling the put-back prompt leaves its text in the box: the next
// prompt is still typed into an emptied one.
func TestQueueCancelPutBackNextTypesClean(t *testing.T) {
	s, ctl, c, now := putBackAfterAStop(t)
	front, _ := s.Queue.Next("k3f9a2")
	if _, ok, err := s.Queue.Cancel("k3f9a2", front.ID); !ok || err != nil {
		t.Fatalf("cancel: %v %v", ok, err)
	}
	turn(s.Store)
	s.deliver(now.Add(time.Second))
	if got := sentTexts(ctl); len(got) != 1 || got[0] != `k3f9a2 "second" false` {
		t.Fatalf("typed %v", got)
	}
	if len(c.how) != 1 || c.how[0] != "clean" || c.lines[0] != 2 {
		t.Errorf("typed as %v, lines %v, want clean over 2 lines", c.how, c.lines)
	}
}

// A send refused before any key (the agent exited, no terminal, the
// session gone before the paste) leaves nothing in the box: the next try
// is typed plain.
func TestQueueRefusedSendTypesPlain(t *testing.T) {
	old := queueRetry
	queueRetry = time.Millisecond
	t.Cleanup(func() { queueRetry = old })
	for _, fail := range []error{apperrors.ErrAgentExited, apperrors.ErrReadOnly, apperrors.ErrAgentNotFound, errors.New("tmux: no such session")} {
		s, ctl, _ := newQueueServer(t, t.TempDir()+"/prompt-queue.json")
		c := withClean(s, ctl)
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
		s.Queue.Add("k3f9a2", "first", "web", false)
		c.fail = fail
		now := time.Now()
		s.deliver(now)
		s.deliver(now.Add(time.Second))
		if len(c.how) != 1 || c.how[0] != "plain" {
			t.Errorf("after %v: typed as %v, want plain", fail, c.how)
		}
	}
}
