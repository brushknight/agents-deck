package queue

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// cleanTerm is the fake terminal that can also type into an emptied input
// box, and can fail the next prompt. Like the daemon, PromptClean takes the
// agent's lock itself and PromptCleanHeld needs it held: a call that would
// wait on the caller's own lock is noted, not typed.
type cleanTerm struct {
	*terminal
	how   []string // "plain" or "clean", per prompt typed
	lines []int    // the lines emptied, per clean prompt
	fail  error    // the next prompt fails with it
}

func (c *cleanTerm) held(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	unlock, err := c.locks.LockContext(ctx, id)
	if err != nil {
		return true
	}
	unlock()
	return false
}

func (c *cleanTerm) failing() error {
	err := c.fail
	c.fail = nil
	return err
}

func (c *cleanTerm) Prompt(id, text string, interrupt bool) error {
	return c.PromptHeld(id, text, interrupt)
}

func (c *cleanTerm) PromptHeld(id, text string, interrupt bool) error {
	if err := c.failing(); err != nil {
		return err
	}
	if err := c.terminal.PromptHeld(id, text, interrupt); err != nil {
		return err
	}
	c.how = append(c.how, "plain")
	return nil
}

func (c *cleanTerm) PromptClean(id, text string, lines int) error {
	if c.held(id) {
		c.how = append(c.how, "clean, waiting on a held lock")
		return nil
	}
	return c.typeClean(id, text, lines)
}

func (c *cleanTerm) PromptCleanHeld(id, text string, lines int) error {
	if !c.held(id) {
		c.how = append(c.how, "clean without the lock")
		return nil
	}
	return c.typeClean(id, text, lines)
}

func (c *cleanTerm) typeClean(id, text string, lines int) error {
	if err := c.failing(); err != nil {
		return err
	}
	if err := c.terminal.PromptHeld(id, text, false); err != nil {
		return err
	}
	c.how = append(c.how, "clean")
	c.lines = append(c.lines, lines)
	return nil
}

func cleanDeck(t *testing.T) (*deck, *cleanTerm) {
	d := newDeck(t)
	c := &cleanTerm{terminal: d.term}
	d.p.Prompts = c
	return d, c
}

// partly: typing failed after the paste, before Enter.
var partly = apperrors.TypedPartly(errors.New("tmux: no such session"))

// restart is a deck that stopped while it typed text (the first queued
// prompt) in, started again: a new service over the same file, its first
// pass done. The prompt is first in the queue again, held.
func restart(t *testing.T, d *deck) {
	t.Helper()
	it, _ := d.q.Next("a1")
	if ok, err := d.q.Send(it.ID, d.now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	d.s = New(&Marks{}, func() Parts { return d.p })
	d.step(time.Second)
	if why := d.s.m.HeldWhy("a1"); why != HeldStopped {
		t.Fatalf("held %q", why)
	}
}

func (c *cleanTerm) want(t *testing.T, how ...string) {
	t.Helper()
	if !reflect.DeepEqual(c.how, how) {
		t.Errorf("typed as %q, want %q (typed %q)", c.how, how, c.got())
	}
}

// A prompt put back at the start (the deck stopped between the mark and
// Enter) is typed into an emptied box; the next one as usual.
func TestClean_PutBackAfterAStop(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first\nline two", "web", false)
	d.q.Add("a1", "second", "web", false)
	restart(t, d)
	turn(d.st, "a1") // the hold lifts
	d.step(time.Second)
	turn(d.st, "a1")
	d.step(time.Second)
	c.want(t, "clean", "plain")
	if len(c.lines) != 1 || c.lines[0] != 2 {
		t.Errorf("lines %v", c.lines)
	}
	if got := c.got(); len(got) != 2 || got[0] != `a1 "first\nline two" false` || got[1] != `a1 "second" false` {
		t.Errorf("typed %q", got)
	}
}

// A prompt whose typing failed part way is typed into an emptied box the
// next time; one the agent was too busy for is not (nothing was typed).
func TestClean_FailedSend(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first", "web", false)
	c.fail = partly
	d.step(time.Second)
	if d.q.Count("a1") != 1 || len(c.how) != 0 {
		t.Fatalf("after the failure: waiting %d, typed %v", d.q.Count("a1"), c.how)
	}
	d.step(turns.Retry + time.Second)
	c.want(t, "clean")

	turn(d.st, "a1")
	d.q.Add("a1", "second", "web", false)
	c.fail = apperrors.ErrAgentBusy
	d.step(time.Second) // the first one's turn ended: done; "second" meets busy
	if c.fail != nil || d.q.Count("a1") != 1 {
		t.Fatalf("busy not met: fail %v, waiting %d", c.fail, d.q.Count("a1"))
	}
	d.step(time.Second)
	c.want(t, "clean", "plain")
}

// A prompt that started no turn comes back without an emptied box: Enter
// was pressed.
func TestClean_NotTakenTypesPlain(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first", "web", false)
	d.step(time.Second)
	d.step(turns.TurnWait + time.Second) // not taken: back, held
	turn(d.st, "a1")                     // the hold lifts
	d.step(time.Second)
	c.want(t, "plain", "plain")
}

// The mark goes once the prompt is typed clean: if it then starts no turn
// and comes back, Enter was pressed, so it is typed plain.
func TestClean_Once(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first", "web", false)
	c.fail = partly
	d.step(time.Second)
	d.step(turns.Retry + time.Second)    // typed clean, starts no turn
	d.step(turns.TurnWait + time.Second) // not taken: back, held
	turn(d.st, "a1")
	d.step(time.Second)
	c.want(t, "clean", "plain")
}

// A prompt queued in front of the put-back one is typed first, into the
// emptied box: the mark is the agent's, not the prompt's.
func TestClean_FrontAfterAPutBack(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first\nline two", "web", false)
	d.q.Add("a1", "second", "web", false)
	restart(t, d)
	d.q.Add("a1", "urgent", "web", true)
	turn(d.st, "a1")
	d.step(time.Second)
	turn(d.st, "a1")
	d.step(time.Second)
	c.want(t, "clean", "plain")
	if got := c.got(); len(got) != 2 || got[0] != `a1 "urgent" false` || got[1] != `a1 "first\nline two" false` || c.lines[0] != 2 {
		t.Errorf("typed %q, lines %v", got, c.lines)
	}
}

// Cancelling the put-back prompt leaves its text in the box: the next
// prompt is still typed into an emptied one, also one sent at once.
func TestClean_CancelPutBack(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first\nline two", "web", false)
	d.q.Add("a1", "second", "web", false)
	restart(t, d)
	front, _ := d.q.Next("a1")
	if _, ok, err := d.q.Cancel("a1", front.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	turn(d.st, "a1")
	d.step(time.Second)
	c.want(t, "clean")
	if got := c.got(); len(got) != 1 || got[0] != `a1 "second" false` || c.lines[0] != 2 {
		t.Errorf("typed %q, lines %v", got, c.lines)
	}
}

// A queue-mode prompt typed in at once into a box the queue left text in
// is typed clean too; one whose Enter failed is kept in the queue, and the
// next try empties the box first.
func TestClean_SentAtOnce(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first\nline two", "web", false)
	c.fail = partly
	d.step(time.Second) // pasted, no Enter: back in the queue
	front, _ := d.q.Next("a1")
	if _, ok, err := d.q.Cancel("a1", front.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if sent, err := d.send(t, prompt.Queue, "now then"); err != nil || !sent.Now {
		t.Fatalf("%+v %v", sent, err)
	}
	turn(d.st, "a1")
	d.step(time.Second)
	c.fail = partly
	// Pasted, no Enter: kept in the queue, and the next try empties the box
	// first.
	if sent, err := d.send(t, prompt.Queue, "one\ntwo\nthree"); err != nil || !sent.Queued {
		t.Fatalf("%+v %v", sent, err)
	}
	d.step(turns.Retry)
	// Enter went: the box is empty, so the next one is typed plain.
	turn(d.st, "a1")
	d.step(time.Second)
	if sent, err := d.send(t, prompt.Queue, "last"); err != nil || !sent.Now {
		t.Fatalf("%+v %v", sent, err)
	}
	c.want(t, "clean", "clean", "plain")
	if !reflect.DeepEqual(c.lines, []int{2, 3}) {
		t.Errorf("lines %v", c.lines)
	}
}

// A send refused before any key leaves the box as it was: one the queue
// left text in is still emptied on the next try.
func TestClean_RefusedSendKeepsTheMark(t *testing.T) {
	d, c := cleanDeck(t)
	d.q.Add("a1", "first\nline two", "web", false)
	restart(t, d)
	turn(d.st, "a1") // the hold lifts
	c.fail = apperrors.ErrReadOnly
	d.step(time.Second)
	if len(c.how) != 0 || d.q.Count("a1") != 1 {
		t.Fatalf("after the refusal: typed %v, waiting %d", c.how, d.q.Count("a1"))
	}
	d.step(turns.Retry + time.Second)
	c.want(t, "clean")
	if len(c.lines) != 1 || c.lines[0] != 2 {
		t.Errorf("lines %v", c.lines)
	}
}

// A send refused before any key (the agent gone, no terminal, the session
// gone before the paste) leaves nothing in the box: the next try is plain.
func TestClean_RefusedSendTypesPlain(t *testing.T) {
	for _, fail := range []error{apperrors.ErrAgentExited, apperrors.ErrReadOnly, apperrors.ErrAgentNotFound, errors.New("tmux: no such session")} {
		d, c := cleanDeck(t)
		d.q.Add("a1", "first", "web", false)
		c.fail = fail
		d.step(time.Second)
		d.step(turns.Retry + time.Second)
		if !reflect.DeepEqual(c.how, []string{"plain"}) {
			t.Errorf("after %v: typed as %v, want plain", fail, c.how)
		}
	}
}
