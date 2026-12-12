package ble

import (
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// A board that stops taking bytes: a write that waits for room in the
// window gives up after creditWait and ends the link.
func TestWriteGivesUpWithoutCredit(t *testing.T) {
	old := creditWait
	creditWait = 100 * time.Millisecond
	t.Cleanup(func() { creditWait = old })
	c := &Central{stdin: nopWriteCloser{io.Discard}, window: 8}
	s := &Stream{c: c, ID: "aa02", connected: make(chan struct{}), done: make(chan struct{})}
	s.cond = sync.NewCond(&s.mu)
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
}
