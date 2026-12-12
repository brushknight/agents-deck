package ble

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// helperIn is the helper's stdin: it keeps the command lines it gets.
type helperIn struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (h *helperIn) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.Write(p)
}
func (h *helperIn) Close() error { return nil }
func (h *helperIn) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.String()
}

func creditRig(t *testing.T, wait time.Duration) (*Central, *Stream, *helperIn) {
	t.Helper()
	old := creditWait
	creditWait = wait
	t.Cleanup(func() { creditWait = old })
	in := &helperIn{}
	c := &Central{stdin: in, window: 8}
	c.init()
	s := &Stream{c: c, ID: "aa02", connected: make(chan struct{}), done: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
	c.links[s.ID] = s
	return c, s, in
}

// A board that stops taking bytes: a write that waits for room in the
// window gives up after creditWait and ends the link the way Close does:
// the central lets go of it and the helper is told to disconnect, so the
// board can connect again.
func TestWriteGivesUpWithoutCredit(t *testing.T) {
	c, s, in := creditRig(t, 100*time.Millisecond)
	t0 := time.Now()
	n, err := s.Write(make([]byte, 20)) // 8 go out, then no credit comes
	if !errors.Is(err, errNoCredit) || n != 8 {
		t.Fatalf("wrote %d: %v", n, err)
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("gave up after %v", d)
	}
	select {
	case <-s.Done():
	default:
		t.Fatal("the link is still open")
	}
	c.mu.Lock()
	kept := c.links[s.ID] != nil
	c.mu.Unlock()
	if kept {
		t.Error("the central still holds the dead link")
	}
	if !strings.Contains(in.String(), `{"id":"aa02","op":"disconnect"}`) {
		t.Errorf("the helper was not told: %q", in.String())
	}
}

// Credit that comes late, but before creditWait, keeps the link; and the
// timer of a wait that ended doesn't fire later on a healthy link.
func TestLateCreditKeepsTheLink(t *testing.T) {
	_, s, in := creditRig(t, 150*time.Millisecond)
	go func() {
		for i := 0; i < 2; i++ {
			time.Sleep(60 * time.Millisecond)
			s.credit(8)
		}
	}()
	if n, err := s.Write(make([]byte, 20)); err != nil || n != 20 {
		t.Fatalf("wrote %d: %v", n, err)
	}
	time.Sleep(300 * time.Millisecond) // past creditWait from the first wait
	select {
	case <-s.Done():
		t.Fatalf("a healthy link ended: %v", s.Err())
	default:
	}
	if strings.Contains(in.String(), "disconnect") {
		t.Errorf("disconnected: %q", in.String())
	}
}
