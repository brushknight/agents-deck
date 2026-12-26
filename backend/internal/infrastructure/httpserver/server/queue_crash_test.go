package server

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// fileDeck is a deck on real files in dir, as after a start: agents.json
// and prompt-queue.json in dir/q. Its one agent, k3f9a2, is running when
// agents.json doesn't know it yet. The store's delayed saver is off, so
// agents.json changes only when a test calls Flush: a test says how far
// behind it is, not the saver's clock.
func fileDeck(t *testing.T, dir, tool string) (*Server, *turnCtl) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "q"), 0o700)
	s, ctl, _ := newQueueServer(t, filepath.Join(dir, "q", "prompt-queue.json"))
	st := store.New(filestore.AgentFile{Path: filepath.Join(dir, "agents.json")}, "test", "0")
	st.Close()
	st.Load()
	if _, ok := st.Get("k3f9a2"); !ok {
		st.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "sketch", Status: model.Running, Tool: tool}})
	}
	s.Store, ctl.st = st, st
	s.Deck = readdeck.New(st) // the state of the deck it starts again from
	s.Deck.Queued = readdeck.QueuedFunc(s.Queue.Agents)
	return s, ctl
}

// crashed is the deck's files at a kill -9: a copy, which the second deck
// starts from, so nothing the first one does after the "crash" reaches it.
func crashed(t *testing.T, dir string) string {
	t.Helper()
	to := t.TempDir()
	for _, f := range []string{"agents.json", filepath.Join("q", "prompt-queue.json")} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		os.MkdirAll(filepath.Dir(filepath.Join(to, f)), 0o700)
		if err := os.WriteFile(filepath.Join(to, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return to
}

// turn runs one turn in the agent, as you would by typing into it.
func turn(st *store.Store) {
	st.Update("k3f9a2", func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
	finish(st, "k3f9a2")
}

// The deck dies after the mark and before a key is typed, less than the
// store's save delay after the agent went idle: agents.json still says
// running. After the restart the prompt is first in the queue again, and is
// typed in once the agent is idle.
func TestQueueKeptWhenAgentsFileIsBehind(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Store.Flush() // running, on disk
	s1.Queue.Add("k3f9a2", "keep me", "web", false)
	finish(s1.Store, "k3f9a2") // idle; the saver would write it later
	it, _ := s1.Queue.Next("k3f9a2")
	if ok, err := s1.Queue.Send(it.ID, time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// kill -9: nothing typed, agents.json not saved since the agent went idle.

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	if e, _ := s2.Store.Get("k3f9a2"); e.A.Status != model.Running {
		t.Fatalf("loaded %s", e.A.Status)
	}
	now := time.Now()
	s2.deliver(now) // the first pass, at the start
	if s2.Queue.Count("k3f9a2") != 1 || len(s2.Queue.Sent()) != 0 || !strings.Contains(s2.queue.heldWhy("k3f9a2"), "deck stopped") {
		t.Fatalf("after the start: waiting %d, sent %d, held %q", s2.Queue.Count("k3f9a2"), len(s2.Queue.Sent()), s2.queue.heldWhy("k3f9a2"))
	}
	finish(s2.Store, "k3f9a2") // the daemon sees it is idle
	s2.deliver(now.Add(time.Second))
	s2.deliver(now.Add(queueTurnWait + 2*time.Second))
	if got := sentTexts(ctl2); len(got) != 1 || got[0] != `k3f9a2 "keep me" false` {
		t.Fatalf("typed %v, waiting %d", got, s2.Queue.Count("k3f9a2"))
	}
}

// The same crash, agents.json up to date, for a tool whose status the deck
// doesn't trust: the prompt comes back and the queue holds until the
// agent's status moves. It is never taken for done.
func TestQueueKeptForAToolWithoutStatus(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "codex")
	s1.Queue.Add("k3f9a2", "keep me", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.Store.Flush()
	it, _ := s1.Queue.Next("k3f9a2")
	s1.Queue.Send(it.ID, time.Now())

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "codex")
	now := time.Now()
	s2.deliver(now)
	s2.deliver(now.Add(queueTurnWait + time.Second))
	if len(ctl2.prompted) != 0 || s2.Queue.Count("k3f9a2") != 1 || s2.queue.heldWhy("k3f9a2") == "" {
		t.Fatalf("typed %v, waiting %d, held %q", ctl2.prompted, s2.Queue.Count("k3f9a2"), s2.queue.heldWhy("k3f9a2"))
	}
	turn(s2.Store)
	s2.deliver(now.Add(queueTurnWait + 2*time.Second))
	if got := sentTexts(ctl2); len(got) != 1 {
		t.Fatalf("after a turn: %v", got)
	}
}

// The deck dies right after Enter, before agents.json has "running"; the
// turn ends while the deck is down. The prompt was marked typed: after the
// restart it is done, and not typed again, not even after the next turn.
func TestQueueNotTypedTwiceWhenTheTurnEndsWhileDown(t *testing.T) {
	dir := t.TempDir()
	s1, ctl1 := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "do it once", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.Store.Flush() // idle on disk
	s1.deliver(time.Now())
	if len(ctl1.prompted) != 1 {
		t.Fatalf("before the crash: %v", ctl1.prompted)
	}

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	if e, _ := s2.Store.Get("k3f9a2"); e.A.Status != model.Idle {
		t.Fatalf("loaded %s", e.A.Status)
	}
	now := time.Now()
	s2.deliver(now)
	if s2.Queue.Count("k3f9a2") != 0 || len(s2.Queue.Sent()) != 0 || s2.queue.inFlight("k3f9a2") {
		t.Fatalf("after the start: waiting %d, sent %d, in flight %v", s2.Queue.Count("k3f9a2"), len(s2.Queue.Sent()), s2.queue.inFlight("k3f9a2"))
	}
	s2.deliver(now.Add(queueTurnWait + time.Second))
	turn(s2.Store)
	s2.deliver(now.Add(queueTurnWait + 2*time.Second))
	if len(ctl2.prompted) != 0 {
		t.Fatalf("typed again: %v", ctl2.prompted)
	}
}

// The service stops while the agent works on a queued prompt. After the
// restart that prompt is done, and the next one goes once the agent is idle.
func TestQueueCrashDuringTheTurn(t *testing.T) {
	dir := t.TempDir()
	s1, ctl1 := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "one", "web", false)
	s1.Queue.Add("k3f9a2", "two", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.deliver(time.Now())
	if got := sentTexts(ctl1); len(got) != 1 || len(s1.Queue.Sent()) != 1 {
		t.Fatalf("before the crash: typed %v, sent %v", got, s1.Queue.Sent())
	}
	s1.Store.Flush() // running, on disk

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	s2.deliver(time.Now())
	if s2.Queue.Count("k3f9a2") != 1 || len(s2.Queue.Sent()) != 0 {
		t.Fatalf("after the restart: waiting %d, sent %v", s2.Queue.Count("k3f9a2"), s2.Queue.Sent())
	}
	finish(s2.Store, "k3f9a2") // the turn of "one" ended
	s2.deliver(time.Now())
	if got := sentTexts(ctl2); len(got) != 1 || got[0] != `k3f9a2 "two" false` {
		t.Fatalf("after the restart: %v", got)
	}
}

// Every prompt the file marks as sent is settled after a restart, not only
// the first: a typed one left by a done-mark that couldn't be saved is
// done, the one cut off before Enter is first in the queue again.
func TestQueueSettlesEverySentPrompt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "q", "prompt-queue.json")
	os.MkdirAll(filepath.Dir(path), 0o700)
	q := queue.Open(path, filestore.JSON{})
	old, _, _ := q.Add("k3f9a2", "old", "web", false)
	cut, _, _ := q.Add("k3f9a2", "cut off", "web", false)
	q.Add("k3f9a2", "last", "web", false)
	q.Send(old.ID, time.Now())
	q.Typed(old.ID, time.Now())
	q.Send(cut.ID, time.Now())

	s, _ := fileDeck(t, dir, "claude")
	s.deliver(time.Now())
	l := s.Queue.List("k3f9a2")
	if len(s.Queue.Sent()) != 0 || len(l) != 2 || l[0].ID != cut.ID || l[1].Text != "last" {
		t.Fatalf("sent %v, waiting %v", s.Queue.Sent(), l)
	}
}

// The file has the sent mark before a key is typed, and the typed mark
// after.
func TestQueueMarkedBeforeTyping(t *testing.T) {
	dir := t.TempDir()
	s, ctl := fileDeck(t, dir, "claude")
	it, _, _ := s.Queue.Add("k3f9a2", "one", "web", false)
	finish(s.Store, "k3f9a2")
	path := filepath.Join(dir, "q", "prompt-queue.json")
	var at []queue.Item
	s.Ctl = &errCtl{turnCtl: ctl, before: func() { at = queue.Open(path, filestore.JSON{}).Sent() }}
	s.deliver(time.Now())
	if len(at) != 1 || at[0].ID != it.ID || at[0].Typed != nil {
		t.Fatalf("the file while typing: %+v", at)
	}
	if l := queue.Open(path, filestore.JSON{}).Sent(); len(l) != 1 || l[0].Typed == nil {
		t.Fatalf("the file after typing: %+v", l)
	}
}

// errCtl calls before, then types or fails with err.
// One prompt at a time, as the daemon's agent lock makes it.
type errCtl struct {
	*turnCtl
	before func()
	err    error
	mu     sync.Mutex
}

func (c *errCtl) Prompt(id, text string, interrupt bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.before()
	if c.err != nil {
		return c.err
	}
	return c.turnCtl.Prompt(id, text, interrupt)
}

// readOnly makes dir unwritable until the test ends or the returned func runs.
func readOnly(t *testing.T, dir string) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	os.Chmod(dir, 0o500)
	undo := func() { os.Chmod(dir, 0o700) }
	t.Cleanup(undo)
	return undo
}

// A mark that can't be saved types nothing; typing that fails puts the
// prompt back.
func TestQueueNothingTypedWithoutAMark(t *testing.T) {
	dir := t.TempDir()
	s, ctl := fileDeck(t, dir, "claude")
	s.Queue.Add("k3f9a2", "one", "web", false)
	finish(s.Store, "k3f9a2")
	undo := readOnly(t, filepath.Join(dir, "q"))
	now := time.Now()
	s.deliver(now)
	if len(ctl.prompted) != 0 || s.Queue.Count("k3f9a2") != 1 {
		t.Fatalf("typed %v, waiting %d", ctl.prompted, s.Queue.Count("k3f9a2"))
	}
	undo()
	s.Ctl = &errCtl{turnCtl: ctl, before: func() {}, err: errors.New("tmux: no such session")}
	s.deliver(now.Add(queueRetry + time.Second))
	if s.Queue.Count("k3f9a2") != 1 || len(s.Queue.Sent()) != 0 {
		t.Fatalf("typing failed: waiting %d, sent %v", s.Queue.Count("k3f9a2"), s.Queue.Sent())
	}
}

// Typing fails and the put-back can't be saved: the deck keeps it in mind,
// a new prompt doesn't overtake it, and it is put back once the disk works.
func TestQueuePutBackSaveFails(t *testing.T) {
	dir := t.TempDir()
	s, ctl := fileDeck(t, dir, "claude")
	s.Queue.Add("k3f9a2", "keep me", "web", false)
	finish(s.Store, "k3f9a2")
	qdir := filepath.Join(dir, "q")
	undo := readOnly(t, qdir)
	undo()
	s.Ctl = &errCtl{turnCtl: ctl, before: func() { os.Chmod(qdir, 0o500) }, err: errors.New("tmux: no such session")}
	now := time.Now()
	s.deliver(now)
	if !s.queue.inFlight("k3f9a2") || len(s.Queue.Sent()) != 1 {
		t.Fatalf("after the failed put-back: in flight %v, sent %v", s.queue.inFlight("k3f9a2"), s.Queue.Sent())
	}
	s.deliver(now.Add(time.Second)) // still failing
	undo()
	s.Ctl = ctl
	s.deliver(now.Add(2 * time.Second))
	if s.Queue.Count("k3f9a2") != 1 || len(s.Queue.Sent()) != 0 {
		t.Fatalf("disk back: waiting %d, sent %v", s.Queue.Count("k3f9a2"), s.Queue.Sent())
	}
	s.deliver(now.Add(queueRetry + time.Second))
	if got := sentTexts(ctl); len(got) != 1 {
		t.Fatalf("typed %v", got)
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

// The deck starts with the queue folder read-only: the prompt it stopped on
// can't be put back yet. Nothing else is typed into the agent meanwhile, and
// once the folder works it is put back and the queue holds as after any stop.
func TestQueueSettleRetriedAfterAStart(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "keep me", "web", false)
	finish(s1.Store, "k3f9a2")
	s1.Store.Flush()
	it, _ := s1.Queue.Next("k3f9a2")
	s1.Queue.Send(it.ID, time.Now())

	dir = crashed(t, dir)
	s2, ctl2 := fileDeck(t, dir, "claude")
	undo := readOnly(t, filepath.Join(dir, "q"))
	now := time.Now()
	s2.deliver(now)
	if !s2.queue.inFlight("k3f9a2") || len(s2.Queue.Sent()) != 1 {
		t.Fatalf("disk read-only: in flight %v, sent %v", s2.queue.inFlight("k3f9a2"), s2.Queue.Sent())
	}
	undo()
	s2.deliver(now.Add(time.Second))
	if len(ctl2.prompted) != 0 || s2.Queue.Count("k3f9a2") != 1 || !strings.Contains(s2.queue.heldWhy("k3f9a2"), "deck stopped") {
		t.Fatalf("disk back: typed %v, waiting %d, held %q", ctl2.prompted, s2.Queue.Count("k3f9a2"), s2.queue.heldWhy("k3f9a2"))
	}
}

// Typed in, but the typed mark can't be saved: the file still says sent and
// not typed. Later passes leave it to the delivery that follows it (its
// turn), instead of putting it back as a start would: it is not waiting
// again during its turn (a crash then would type it twice), and it is typed
// once.
func TestQueueSettleSkipsThePromptInFlight(t *testing.T) {
	dir := t.TempDir()
	s, ctl := fileDeck(t, dir, "claude")
	s.Queue.Add("k3f9a2", "one", "web", false)
	finish(s.Store, "k3f9a2")
	qdir := filepath.Join(dir, "q")
	undo := readOnly(t, qdir)
	undo()
	s.Ctl = &errCtl{turnCtl: ctl, before: func() { os.Chmod(qdir, 0o500) }}
	now := time.Now()
	s.deliver(now) // typed; the typed mark fails
	undo()
	if l := s.Queue.Sent(); len(l) != 1 || l[0].Typed != nil {
		t.Fatalf("the file after typing: %+v", l)
	}
	s.Ctl = ctl
	s.deliver(now.Add(time.Second)) // during its turn
	if s.Queue.Count("k3f9a2") != 0 || len(s.Queue.Sent()) != 1 {
		t.Fatalf("during its turn: waiting %d, sent %v", s.Queue.Count("k3f9a2"), s.Queue.Sent())
	}
	finish(s.Store, "k3f9a2")
	for i := 2; i < 5; i++ {
		s.deliver(now.Add(time.Duration(i) * time.Second))
	}
	if got := sentTexts(ctl); len(got) != 1 || s.Queue.Count("k3f9a2") != 0 || len(s.Queue.Sent()) != 0 {
		t.Fatalf("typed %v, waiting %d, sent %v", got, s.Queue.Count("k3f9a2"), s.Queue.Sent())
	}
}

// A prompt sent while the queue types its last one in: once the queue has
// run a pass, enqueue settles nothing, so the prompt being typed (sent in
// the file, not yet followed) is not put back: the file says it was typed,
// and it is typed once.
func TestQueueEnqueueWhileTypingSettlesNothing(t *testing.T) {
	dir := t.TempDir()
	s, ctl := fileDeck(t, dir, "claude")
	h := s.UnixHandler(nil)
	s.Queue.Add("k3f9a2", "one", "web", false)
	finish(s.Store, "k3f9a2")
	var wg sync.WaitGroup
	var once sync.Once
	wg.Add(1)
	s.Ctl = &errCtl{turnCtl: ctl, before: func() {
		once.Do(func() {
			go func() { defer wg.Done(); queuePrompt(t, h, "k3f9a2", "two", "") }()
			time.Sleep(200 * time.Millisecond) // the second prompt is in enqueue by now
		})
	}}
	now := time.Now()
	s.deliver(now)
	wg.Wait()
	if l := s.Queue.Sent(); len(l) != 1 || l[0].Text != "one" || l[0].Typed == nil {
		t.Fatalf("the file after typing: %+v, waiting %d", l, s.Queue.Count("k3f9a2"))
	}
	s.Ctl = ctl
	for i := 1; i < 6; i++ {
		finish(s.Store, "k3f9a2")
		s.deliver(now.Add(time.Duration(i) * (queueTurnWait + time.Second)))
	}
	n := 0
	for _, p := range sentTexts(ctl) {
		if strings.Contains(p, `"one"`) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("typed %v", sentTexts(ctl))
	}
}

// The deck dies after the mark and before Enter, and at the next start the
// agent isn't on the deck yet when the queue takes its first look (its row
// never reached agents.json). The prompt comes back and the queue holds
// with no status time. Once the agent is seen, the hold takes the agent's
// statusSince: nothing is typed then, nor on a timer, and the prompt goes
// in once after the agent's status moves.
func TestQueueHeldAtTheStartBeforeTheAgentIsSeen(t *testing.T) {
	dir := t.TempDir()
	s1, _ := fileDeck(t, dir, "claude")
	s1.Queue.Add("k3f9a2", "keep me", "web", false)
	finish(s1.Store, "k3f9a2")
	it, _ := s1.Queue.Next("k3f9a2")
	if ok, err := s1.Queue.Send(it.ID, time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// kill -9: nothing typed, and agents.json was never written.

	dir = crashed(t, dir)
	s2, ctl2, _ := newQueueServer(t, filepath.Join(dir, "q", "prompt-queue.json"))
	st := store.New(filestore.AgentFile{Path: filepath.Join(dir, "agents.json")}, "test", "0")
	st.Close()
	st.Load()
	s2.Store, ctl2.st = st, st
	s2.Deck = readdeck.New(st) // the state of the deck it starts again from
	s2.Deck.Queued = readdeck.QueuedFunc(s2.Queue.Agents)
	if _, ok := st.Get("k3f9a2"); ok {
		t.Fatal("the agent is on the deck at the start")
	}
	now := time.Now()
	s2.deliver(now) // the first pass: the agent isn't seen yet
	if s2.Queue.Count("k3f9a2") != 1 || len(s2.Queue.Sent()) != 0 || !strings.Contains(s2.queue.heldWhy("k3f9a2"), "deck stopped") {
		t.Fatalf("after the start: waiting %d, sent %d, held %q", s2.Queue.Count("k3f9a2"), len(s2.Queue.Sent()), s2.queue.heldWhy("k3f9a2"))
	}

	// The daemon finds the agent, idle.
	st.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "sketch", Status: model.Running, Tool: "claude"}})
	finish(st, "k3f9a2")
	s2.deliver(now.Add(time.Second))                   // the hold takes the agent's statusSince
	s2.deliver(now.Add(2 * time.Second))               // same status: still held
	s2.deliver(now.Add(queueTurnWait + 3*time.Second)) // never on a timer
	if len(ctl2.prompted) != 0 || s2.Queue.Count("k3f9a2") != 1 || !strings.Contains(s2.queue.heldWhy("k3f9a2"), "deck stopped") {
		t.Fatalf("while its status hasn't moved: typed %v, waiting %d, held %q", ctl2.prompted, s2.Queue.Count("k3f9a2"), s2.queue.heldWhy("k3f9a2"))
	}

	turn(st) // you run a turn in the agent
	s2.deliver(now.Add(queueTurnWait + 4*time.Second))
	if got := sentTexts(ctl2); len(got) != 1 || got[0] != `k3f9a2 "keep me" false` {
		t.Fatalf("after a turn: typed %v, waiting %d, held %q", got, s2.Queue.Count("k3f9a2"), s2.queue.heldWhy("k3f9a2"))
	}
	if why := s2.queue.heldWhy("k3f9a2"); why != "" {
		t.Errorf("still held after the turn: %q", why)
	}
}
