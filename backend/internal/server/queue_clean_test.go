package server

import (
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// cleanCtl is turnCtl that can also type into an emptied input line
// (CleanPrompter), and can fail the next prompt part way.
type cleanCtl struct {
	*turnCtl
	how  []string // "plain" or "clean", per prompt typed
	fail error    // the next prompt fails with it
}

func (c *cleanCtl) Prompt(id, text string, interrupt bool) error {
	if err := c.failing(); err != nil {
		return err
	}
	c.how = append(c.how, "plain")
	return c.turnCtl.Prompt(id, text, interrupt)
}

func (c *cleanCtl) PromptClean(id, text string) error {
	if err := c.failing(); err != nil {
		return err
	}
	c.how = append(c.how, "clean")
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

// A prompt whose typing failed part way is typed into an emptied line the
// next time; one the agent was too busy for is not (nothing was typed).
func TestQueueFailedSendTypesClean(t *testing.T) {
	old := queueRetry
	queueRetry = time.Millisecond
	t.Cleanup(func() { queueRetry = old })
	s, ctl, _ := newQueueServer(t, t.TempDir()+"/prompt-queue.json")
	c := withClean(s, ctl)
	s.Store.Add(&store.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	s.Queue.Add("k3f9a2", "first", "web", false)

	c.fail = errors.New("tmux: no such session")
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
	s.deliver(now.Add(2 * time.Second)) // the first one's turn ended: done
	c.fail = ErrBusy
	s.deliver(now.Add(3 * time.Second))
	s.deliver(now.Add(4 * time.Second))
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
	s.Store.Add(&store.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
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
	s.Store.Add(&store.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	s.Queue.Add("k3f9a2", "first", "web", false)
	c.fail = errors.New("tmux: no such session")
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
