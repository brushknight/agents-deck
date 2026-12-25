package project

import (
	"bytes"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// A project's body is read up to 4096 bytes, as the API has always read
// it: a valid body of exactly 4096 bytes is taken, and one byte more is
// cut off, so it isn't valid JSON any more. Nothing is written for it.
func TestPageProjectBodyLimit(t *testing.T) {
	book, repo, _ := newTestBook()
	b := newPageBus(book)
	body := func(name string, size int) string {
		s := `{"name":"` + name + `","folders":["` + quay + `"]`
		return s + strings.Repeat(" ", size-len(s)-1) + "}"
	}
	if got := body("quay", 4097); len(got) != 4097 {
		t.Fatalf("pad: %d bytes", len(got))
	}
	_, err := pageCreate(b, body("quay", 4097))
	if code, msg := refusedWith(err); code != 400 || msg != "the body is not valid JSON" {
		t.Fatalf("4097 bytes: %v", err)
	}
	if n := len(repo.list); n != 0 {
		t.Fatalf("a refused body wrote %d projects", n)
	}
	p, err := pageCreate(b, body("quay", 4096))
	if err != nil || p.Name != "quay" {
		t.Fatalf("4096 bytes: %+v %v", p, err)
	}
	if _, err := pageUpdate(b, "quay", body("dock", 4097)); func() int { c, _ := refusedWith(err); return c }() != 400 {
		t.Fatalf("update, 4097 bytes: %v", err)
	}
	if p, err := pageUpdate(b, "quay", body("dock", 4096)); err != nil || p.Name != "dock" {
		t.Fatalf("update, 4096 bytes: %+v %v", p, err)
	}
}

// slowStarter is an agent that isn't ready until ready is closed.
type slowStarter struct {
	fakeStarter
	ready   chan struct{}
	waiting chan struct{} // closed once WaitReady is called
	once    sync.Once
}

func (f *slowStarter) WaitReady(id string, timeout time.Duration) error {
	f.once.Do(func() { close(f.waiting) })
	<-f.ready
	return f.fakeStarter.WaitReady(id, timeout)
}

// A start answers before its first prompt is typed: the prompt waits for
// the agent to be ready, after the answer, and goes in once, as the
// caller's prompt.
func TestPageStartAnswersBeforeThePrompt(t *testing.T) {
	book, _, _ := newTestBook()
	b, sent := newPageBuses(book, "")
	book.Add(project.Project{Name: "harbor", Folders: []string{app}})
	st := &slowStarter{ready: make(chan struct{}), waiting: make(chan struct{})}
	book.starter = func() Starter { return st }
	answered := make(chan Started, 1)
	go func() {
		s, err := pageStart(b, "harbor", `{"prompt":"fix the tests"}`)
		if err != nil {
			t.Error(err)
		}
		answered <- s
	}()
	var s Started
	select {
	case s = <-answered:
	case <-time.After(5 * time.Second):
		close(st.ready)
		t.Fatal("the start waited for the agent to be ready")
	}
	if s.ID != "a1" || s.Prompt != "fix the tests" || len(sent.list()) != 0 {
		t.Fatalf("answer %+v, %d prompts sent before it", s, len(sent.list()))
	}
	<-st.waiting // the prompt is waiting for the agent
	close(st.ready)
	want := agentprompt.AgentPromptCommand{AgentID: "a1", Text: "fix the tests", Mode: prompt.Now, Caller: here}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got := sent.list(); len(got) == 1 && got[0] == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first prompt: %+v", sent.list())
		}
	}
	// While the agent got ready it waited in the queue file, and was taken
	// back out before it was typed in.
	kept, back := sent.keeps()
	keep := agentprompt.AgentPromptCommand{AgentID: "a1", Text: "fix the tests", Mode: prompt.Queue, Keep: true, Caller: here}
	if len(kept) != 1 || kept[0] != keep || len(back) != 1 || back[0] != "qkept1" {
		t.Errorf("kept %+v, taken back %v", kept, back)
	}
}

// askingStarter is a new agent that asks to trust its folder first.
type askingStarter struct{ fakeStarter }

func (f *askingStarter) WaitReady(id string, timeout time.Duration) error {
	f.fakeStarter.WaitReady(id, timeout)
	return apperrors.ErrAgentAsking
}

// A start whose agent asks to trust its folder first keeps its first prompt:
// it goes in the agent's queue, typed in once the question is answered and
// the agent is idle, and the log says so. It used to be dropped, with only
// "first prompt not sent" in the log.
func TestPageStartQueuesTheFirstPromptWhileTheAgentAsks(t *testing.T) {
	var buf lockedBuf
	log.SetOutput(&buf)
	flags := log.Flags()
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	book, _, _ := newTestBook()
	b, sent := newPageBuses(book, "q7ab2c")
	book.Add(project.Project{Name: "harbor", Folders: []string{app}})
	book.starter = func() Starter { return &askingStarter{} }
	if _, err := pageStart(b, "harbor", `{"prompt":"fix the tests"}`); err != nil {
		t.Fatal(err)
	}
	// It went in the queue as the agent started, and stays there.
	want := agentprompt.AgentPromptCommand{AgentID: "a1", Text: "fix the tests", Mode: prompt.Queue, Keep: true, Caller: here}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if kept, _ := sent.keeps(); len(kept) == 1 && kept[0] == want {
			break
		}
		if time.Now().After(deadline) {
			kept, _ := sent.keeps()
			t.Fatalf("first prompt: %+v", kept)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(buf.String(), "first prompt queued"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("log: %s", buf.String())
		}
	}
	if l := buf.String(); !strings.Contains(l, "project harbor: agent a1: first prompt queued: it asks something before it can work: answer it; the first prompt is queued (q7ab2c)") {
		t.Errorf("log: %s", l)
	}
	if _, back := sent.keeps(); len(sent.list()) != 0 || len(back) != 0 {
		t.Errorf("sent %+v, taken back %v: it should wait in the queue", sent.list(), back)
	}
}

// lockedBuf is a log written from another goroutine.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
