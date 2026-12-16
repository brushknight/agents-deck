package decklink

import (
	"context"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"testing"
	"time"
)

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// A port taken off the list leaves Status only once its session has ended:
// Admin.release (flashing a board on USB) waits for the port to leave Status
// and then opens it itself, so the deck must have let go by then. And the
// stop happens outside the Manager's lock: Status answers meanwhile.
func TestPortLeavesStatusOnlyOnceClosed(t *testing.T) {
	m := &Manager{Ports: func() []boardlink.PortConfig { return nil },
		Holders: func([]string) map[string]string { return map[string]string{} }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan struct{})
	go func() { m.Run(ctx); close(ran) }()
	defer func() { cancel(); <-ran }()
	for started := false; !started; time.Sleep(time.Millisecond) {
		m.mu.Lock()
		started = m.running != nil
		m.mu.Unlock()
	}

	const path = "/dev/cu.made-up-board"
	sctx, scancel := context.WithCancel(ctx)
	run := &portRun{cancel: scancel, file: closerFunc(func() error { return nil }), done: make(chan struct{})}
	go func() {
		<-sctx.Done()
		time.Sleep(300 * time.Millisecond) // a session that takes a while to end
		close(run.done)
	}()
	m.mu.Lock()
	m.running[path] = run
	m.status[path] = boardlink.PortStatus{Path: path, State: "connected"}
	m.mu.Unlock()

	deadline := time.Now().Add(10 * time.Second)
	var slowest time.Duration
	for {
		listed := false
		t0 := time.Now()
		for _, st := range m.Status() {
			listed = listed || st.Path == path
		}
		slowest = max(slowest, time.Since(t0))
		if !listed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the port never left Status")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-run.done:
	default:
		t.Fatal("the port left Status while its session still held it")
	}
	if slowest > 150*time.Millisecond {
		t.Errorf("Status waited %v: the stop held the Manager's lock", slowest)
	}
}
