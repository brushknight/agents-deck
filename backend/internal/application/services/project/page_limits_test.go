package project

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/project"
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
// the agent to be ready, after the answer, and is typed once, as it was.
func TestPageStartAnswersBeforeThePrompt(t *testing.T) {
	book, _, _ := newTestBook()
	b := newPageBus(book)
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
	st.mu.Lock()
	typed := len(st.prompted)
	st.mu.Unlock()
	if s.ID != "a1" || s.Prompt != "fix the tests" || typed != 0 {
		t.Fatalf("answer %+v, %d prompts typed before it", s, typed)
	}
	<-st.waiting // the prompt is waiting for the agent
	close(st.ready)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		st.mu.Lock()
		got := st.prompted["a1"]
		st.mu.Unlock()
		if got == "fix the tests interrupt=false" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first prompt: %q", got)
		}
	}
}
