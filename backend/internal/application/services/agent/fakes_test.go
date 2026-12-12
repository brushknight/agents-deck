package agent

import (
	"fmt"
	"sync"
)

// fakeController records the calls the service makes.
type fakeController struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeController) note(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return f.err
}

func (f *fakeController) Answer(id, promptID, key string) error {
	return f.note(fmt.Sprintf("answer %s %s %s", id, promptID, key))
}
func (f *fakeController) Focus(id string) error     { return f.note("focus " + id) }
func (f *fakeController) Interrupt(id string) error { return f.note("interrupt " + id) }
func (f *fakeController) Dismiss(id string) error   { return f.note("dismiss " + id) }
func (f *fakeController) Resume(id string) error    { return f.note("resume " + id) }
