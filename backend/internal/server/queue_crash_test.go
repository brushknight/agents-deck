package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// sameStatus gives the agent in s2 the status and statusSince it had in s1,
// as agents.json brings them back after a restart.
func sameStatus(t *testing.T, s1, s2 *Server, id string) {
	t.Helper()
	e, ok := s1.Store.Get(id)
	if !ok {
		t.Fatalf("no %s", id)
	}
	s2.Store.Update(id, func(x *store.Entry) bool {
		x.A.Status, x.A.StatusSince = e.A.Status, e.A.StatusSince
		return true
	})
}

// The service stops after the prompt is marked as sent and before a key is
// typed. After the restart the prompt is still there: it isn't typed twice
// into a state that may have eaten it, and it isn't lost. It comes back and
// goes in once the agent's status moves.
func TestQueueCrashBeforeTyping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt-queue.json")
	s1, _, _ := newQueueServer(t, path)
	queuePrompt(t, s1.UnixHandler(nil), "busy", "keep me", "")
	finish(s1.Store, "busy")
	e, _ := s1.Store.Get("busy")
	it, _ := s1.Queue.Next("busy")
	if ok, err := s1.Queue.Send(it.ID, e.A.StatusSince, time.Now()); !ok || err != nil {
		t.Fatalf("send: %v %v", ok, err)
	}
	// crash: nothing typed, s1 is gone.

	s2, ctl2, _ := newQueueServer(t, path)
	sameStatus(t, s1, s2, "busy")
	now := time.Now()
	s2.deliver(now)
	if len(ctl2.prompted) != 0 {
		t.Fatalf("typed again at once: %v", ctl2.prompted)
	}
	s2.deliver(now.Add(queueTurnWait + time.Second)) // it started no turn: back, and the queue holds
	if len(ctl2.prompted) != 0 || s2.Queue.Count("busy") != 1 || s2.queue.heldWhy("busy") == "" {
		t.Fatalf("after the wait: typed %v, %d waiting, held %q", ctl2.prompted, s2.Queue.Count("busy"), s2.queue.heldWhy("busy"))
	}
	// Its status moves: the question that ate it was answered, a turn ran.
	s2.Store.Update("busy", func(e *store.Entry) bool { e.SetStatus(model.Running); return true })
	finish(s2.Store, "busy")
	s2.deliver(now.Add(queueTurnWait + 2*time.Second))
	if got := sentTexts(ctl2); len(got) != 1 || got[0] != `busy "keep me" false` {
		t.Fatalf("after the status moved: %v", got)
	}
}

// The service stops while the agent works on a queued prompt. After the
// restart its turn is over: the prompt is done, typed once, and the next
// one goes.
func TestQueueCrashDuringTheTurn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt-queue.json")
	s1, ctl1, _ := newQueueServer(t, path)
	h := s1.UnixHandler(nil)
	queuePrompt(t, h, "busy", "one", "")
	queuePrompt(t, h, "busy", "two", "")
	finish(s1.Store, "busy")
	s1.deliver(time.Now())
	if got := sentTexts(ctl1); len(got) != 1 {
		t.Fatalf("before the crash: %v", got)
	}
	b, _ := os.ReadFile(path)
	if n := len(s1.Queue.Sent()); n != 1 {
		t.Fatalf("%d sent in the file, want 1: %s", n, b)
	}
	// crash while it runs "one".

	s2, ctl2, _ := newQueueServer(t, path)
	sameStatus(t, s1, s2, "busy")
	if s2.Queue.Count("busy") != 1 {
		t.Fatalf("waiting after the restart: %d, want 1", s2.Queue.Count("busy"))
	}
	if code, out := queuePrompt(t, s2.UnixHandler(nil), "busy", "three", ""); code != 202 || out["status"] != "queued" {
		t.Fatalf("a prompt while one is in flight: %d %v", code, out)
	}
	finish(s2.Store, "busy") // the turn of "one" ended
	s2.deliver(time.Now())
	if got := sentTexts(ctl2); len(got) != 1 || got[0] != `busy "two" false` {
		t.Fatalf("after the restart: %v", got)
	}
	for _, it := range s2.Queue.Sent() {
		if it.Text == "one" {
			t.Fatal(`"one" is still in the file`)
		}
	}
}

// A queued prompt marked as sent is not waiting: the API lists it no more.
func TestQueueSentIsNotListed(t *testing.T) {
	s, _, _ := newQueueServer(t, filepath.Join(t.TempDir(), "q.json"))
	queuePrompt(t, s.UnixHandler(nil), "busy", "one", "")
	finish(s.Store, "busy")
	s.deliver(time.Now())
	if e, _ := s.Store.Get("busy"); e.A.Status != model.Running {
		t.Fatalf("status %s", e.A.Status)
	}
	w := do(s.UnixHandler(nil), "GET", "/v1/agents/busy/queue", "", nil)
	if w.Body.String() != "{\"queue\":[]}\n" {
		t.Fatalf("listed: %s", w.Body)
	}
}
