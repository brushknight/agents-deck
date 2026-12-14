package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// While the CPU guard holds, a prompt typed in at once is still followed:
// once its turn has run, a person's next queue-mode prompt to the idle
// agent goes in at once too, as the guard promises.
func TestQueueGuardFollowsAPromptSentAtOnce(t *testing.T) {
	s, ctl, _ := newQueueServer(t, filepath.Join(t.TempDir(), "q.json"))
	s.Store.Add(&store.Entry{A: model.Agent{ID: "m7c2b9", Title: "notes", Status: model.Idle, Tool: "claude"}})
	s.Guard = &fakeHold{on: true}
	h := s.UnixHandler(nil)
	if code, out := queuePrompt(t, h, "m7c2b9", "first", ""); code != http.StatusOK {
		t.Fatalf("first: %d %v", code, out)
	}
	s.Store.Update("m7c2b9", func(e *store.Entry) bool { e.SetStatus(model.Running); return true })
	finish(s.Store, "m7c2b9") // its turn ran
	s.deliver(time.Now())
	if code, out := queuePrompt(t, h, "m7c2b9", "second", ""); code != http.StatusOK || out["status"] != "sent" {
		t.Errorf("second: %d %v, typed %v", code, out, ctl.prompted)
	}
}

// A queue-mode prompt that would only be kept goes in the queue at once,
// even while another action holds the agent, on the unix socket and
// through Dispatch alike.
func TestQueueKeepsAPromptWhileTheAgentIsHeld(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"))
	s.Store.Update("a1", func(e *store.Entry) bool { e.SetStatus(model.Running); return true })
	s.Queue.Add("a1", "waiting already", "web", false)
	release := ctl.locks.Lock("a1")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	t0 := time.Now()
	w := do(withContext{s.UnixHandler(nil), ctx}, "POST", "/v1/agents/a1/prompt", `{"text": "next", "mode": "queue"}`, nil)
	if w.Code != http.StatusAccepted || time.Since(t0) > time.Second {
		t.Errorf("unix socket: %d %s after %v", w.Code, w.Body, time.Since(t0))
	}
	panel, _ := s.Devices.Get("panel")
	t0 = time.Now()
	if code, out := s.Dispatch(panel, "POST", "/v1/agents/a1/prompt", []byte(`{"text": "after that", "mode": "queue"}`)); code != http.StatusAccepted || time.Since(t0) > time.Second {
		t.Errorf("Dispatch: %d %s after %v", code, out, time.Since(t0))
	}
	if s.Queue.Count("a1") != 3 || len(ctl.got()) != 0 {
		t.Errorf("waiting %d, typed %q", s.Queue.Count("a1"), ctl.got())
	}
}

// The worker types a queued prompt in with the agent's lock held, and with
// PromptHeld, so it never waits on the lock it holds.
func TestQueueWorkerTypesUnderTheSharedLock(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"))
	s.Queue.Add("a1", "from the queue", "web", false)
	done := make(chan struct{})
	go func() { s.deliver(time.Now()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker hung: a lock taken twice?")
	}
	if got := ctl.got(); !reflect.DeepEqual(got, []string{"PromptHeld from the queue"}) {
		t.Errorf("typed %q", got)
	}
}

// Taking a queued prompt back types nothing, so it doesn't wait for a held
// agent.
func TestQueueCancelDoesntWaitForTheLock(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"))
	it, _, _ := s.Queue.Add("a1", "never mind", "web", false)
	release := ctl.locks.Lock("a1")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if w := do(withContext{s.UnixHandler(nil), ctx}, "POST", "/v1/agents/a1/queue/"+it.ID+"/cancel", "", nil); w.Code != http.StatusNoContent {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// A queue-mode prompt typed in at once says so in its audit line.
func TestQueueSentNowIsAudited(t *testing.T) {
	s, _, _ := newQueueServer(t, filepath.Join(t.TempDir(), "q.json"))
	s.Store.Add(&store.Entry{A: model.Agent{ID: "m7c2b9", Title: "notes", Status: model.Idle, Tool: "claude"}})
	if code, out := queuePrompt(t, s.UnixHandler(nil), "m7c2b9", "go", ""); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"action":"POST /v1/agents/m7c2b9/prompt","status":200,"detail":"sent now"`) {
		t.Errorf("audit: %s", b)
	}
}

// After a start, the first queue-mode prompt settles the queue first: a
// prompt the deck stopped on comes back before it, so the new one is kept
// behind it, not typed in on top.
func TestQueueFirstPromptAfterAStartSettlesFirst(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "keep me", "web", false)
	it, _ := s1.Queue.Next("k3f9a2")
	if ok, err := s1.Queue.Send(it.ID, time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// kill -9 before a key was typed.

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	finish(s2.Store, "k3f9a2")
	code, out := queuePrompt(t, s2.UnixHandler(nil), "k3f9a2", "new", "")
	if code != http.StatusAccepted || len(ctl2.prompted) != 0 {
		t.Errorf("%d %v, typed %v", code, out, ctl2.prompted)
	}
	if l := s2.Queue.List("k3f9a2"); len(l) != 2 || l[0].Text != "keep me" {
		t.Errorf("queue %+v", l)
	}
}
