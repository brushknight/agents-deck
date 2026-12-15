package agentlock

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// One holder per agent at a time; other agents don't wait for it.
func TestOneAtATimePerAgent(t *testing.T) {
	var l Locks
	var inside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := l.Lock("a1")
			defer unlock()
			if n := inside.Add(1); n != 1 {
				t.Errorf("%d holders at once", n)
			}
			time.Sleep(time.Millisecond)
			inside.Add(-1)
		}()
	}
	unlock := l.Lock("a1")
	done := make(chan struct{})
	go func() { l.Lock("b2")(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("another agent waited")
	}
	unlock()
	wg.Wait()
	if n := l.held(); n != 0 {
		t.Errorf("%d locks kept after use", n)
	}
}

// Unlocking twice is harmless: the second call doesn't free the lock the
// next holder has taken (restartNow calls its unlock twice).
func TestUnlockTwice(t *testing.T) {
	var l Locks
	unlock := l.Lock("a1")
	second := make(chan func())
	go func() { second <- l.Lock("a1") }()
	for l.users("a1") < 2 { // the second holder waits
		time.Sleep(time.Millisecond)
	}
	unlock()
	unlock2 := <-second
	unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if third, err := l.LockContext(ctx, "a1"); err == nil {
		third()
		t.Fatal("a third holder got in while the second held the agent")
	}
	unlock2()
	unlock2()
	l.Lock("a1")()
	if n := l.held(); n != 0 {
		t.Errorf("%d locks kept", n)
	}
}

// A wait for the lock gives up when its context ends, and holds nothing.
func TestLockContextGivesUp(t *testing.T) {
	var l Locks
	unlock := l.Lock("a1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.LockContext(ctx, "a1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waited: %v", err)
	}
	unlock()
	again, err := l.LockContext(context.Background(), "a1")
	if err != nil {
		t.Fatal(err)
	}
	again()
	if n := l.held(); n != 0 {
		t.Errorf("%d locks kept", n)
	}
}

// users is how many hold or wait for id (tests).
func (l *Locks) users(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.m[id]; k != nil {
		return k.users
	}
	return 0
}
