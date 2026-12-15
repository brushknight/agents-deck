package queue

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// A queue-mode prompt sent while the worker types a queued one in, before
// the worker has marked it in flight, waits for that prompt's turn: it is
// queued, not typed in on top of it.
func TestQueue_SentWhileTheWorkerTypes(t *testing.T) {
	d := newDeck(t)
	d.q.Add("a1", "queued", "web", false)
	answer := make(chan Sent, 1)
	var arm atomic.Bool
	now := d.now
	d.p.Now = func() time.Time {
		// The worker asks the time right after typing, before it sets the
		// mark: send a prompt then, and give it the time to go in.
		if arm.CompareAndSwap(true, false) {
			go func() {
				sent, err := d.send(t, prompt.Queue, "at once?")
				if err != nil {
					t.Error(err)
				}
				answer <- sent
			}()
			select {
			case sent := <-answer:
				answer <- sent
			case <-time.After(300 * time.Millisecond):
			}
		}
		return now
	}
	arm.Store(true)
	d.s.Deliver(now)
	sent := <-answer
	if sent.Now || !sent.Queued {
		t.Errorf("%+v, typed %q", sent, d.term.got())
	}
	if got := d.term.got(); len(got) != 1 || got[0] != `a1 "queued" false` {
		t.Errorf("typed %q", got)
	}
}

// The worker and a queue-mode prompt to the same idle agent race for it,
// again and again: the agent never gets both in one turn. Either the prompt goes
// in at once and the queued one waits, or the queued one goes in and the
// prompt is queued behind it.
func TestQueue_WorkerAndAPromptRace(t *testing.T) {
	for round := range 50 {
		d := newDeck(t)
		d.q.Add("a1", "queued", "web", false)
		var wg sync.WaitGroup
		var sent Sent
		wg.Add(2)
		go func() { defer wg.Done(); d.s.Deliver(d.now) }()
		go func() {
			defer wg.Done()
			var err error
			if sent, err = d.send(t, prompt.Queue, "at once?"); err != nil {
				t.Error(err)
			}
		}()
		wg.Wait()
		if got := d.term.got(); len(got) != 1 || sent.Now == (got[0] == `a1 "queued" false`) {
			t.Fatalf("round %d: %+v, typed %q", round, sent, got)
		}
	}
}

// A queue-mode prompt that goes in at once after the worker took a queued
// prompt from the file, but before the worker had the agent: the worker
// sees it in flight once the agent is its own, and puts its prompt back to
// wait for that turn.
func TestQueue_WorkerChecksAgainUnderTheLock(t *testing.T) {
	d := newDeck(t)
	d.q.Add("a1", "queued", "web", false)
	release := d.term.locks.Lock("a1") // another action holds the agent
	done := make(chan struct{})
	go func() { d.s.Deliver(d.now); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, ok := d.q.Next("a1"); !ok {
			break // taken from the file: the worker now waits for the agent
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker never took the queued prompt")
		}
		time.Sleep(time.Millisecond)
	}
	// The prompt goes in while this test holds the agent (so the service
	// is given no lock to take for it).
	p := d.p
	p.Locks = nil
	d.s = New(d.s.m, func() Parts { return p })
	if sent, err := d.send(t, prompt.Queue, "at once"); err != nil || !sent.Now {
		t.Fatalf("%+v %v", sent, err)
	}
	release()
	<-done
	if got := d.term.got(); len(got) != 1 || got[0] != `a1 "at once" false` {
		t.Errorf("typed %q", got)
	}
	if it, ok := d.q.Next("a1"); !ok || it.Text != "queued" {
		t.Errorf("the queued prompt isn't back: %+v %v", it, ok)
	}
}
