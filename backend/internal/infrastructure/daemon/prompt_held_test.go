package daemon

import (
	"reflect"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// PromptHeld and TypeHeld type in while their caller (the bus, the queue
// worker) holds the agent's lock, so they never wait on it; Prompt still
// takes it itself, for its other callers.
func TestPromptHeldDoesntLock(t *testing.T) {
	a, b := afterInterrupt, beforeEnter
	afterInterrupt, beforeEnter = time.Millisecond, time.Millisecond
	t.Cleanup(func() { afterInterrupt, beforeEnter = a, b })
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	f := &timedTerm{}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: f}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-k3f9a2"), A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle, Cwd: t.TempDir()}})
	unlock := d.Locks().Lock("k3f9a2")
	done := make(chan error, 2)
	go func() { done <- d.PromptHeld("k3f9a2", "hi", false) }()
	go func() { done <- d.TypeHeld("k3f9a2", "ahead") }()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("PromptHeld or TypeHeld waited on the lock its caller holds")
		}
	}
	unlock()
	unlock = d.Locks().Lock("k3f9a2")
	go func() { done <- d.Prompt("k3f9a2", "later", false) }()
	select {
	case <-done:
		t.Fatal("Prompt didn't wait for the held lock")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// PromptCleanHeld empties the box and types in under the lock its caller
// (the queue worker) holds, without waiting on it; PromptClean still takes
// the lock itself.
func TestPromptCleanHeldDoesntLock(t *testing.T) {
	a, b := afterInterrupt, beforeEnter
	afterInterrupt, beforeEnter = time.Millisecond, time.Millisecond
	t.Cleanup(func() { afterInterrupt, beforeEnter = a, b })
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	f := &timedTerm{}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: f}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-k3f9a2"), A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle, Cwd: t.TempDir()}})
	unlock := d.Locks().Lock("k3f9a2")
	done := make(chan error, 1)
	go func() { done <- d.PromptCleanHeld("k3f9a2", "hi", 2) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PromptCleanHeld waited on the lock its caller holds")
	}
	// It empties the two lines left in the box, then types the prompt.
	f.mu.Lock()
	got := append([]string(nil), f.events...)
	f.mu.Unlock()
	want := []string{string(terminal.ClearLine), string(terminal.Backspace), string(terminal.ClearLine), "paste hi", string(terminal.Enter)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("typed %q, want %q", got, want)
	}
	go func() { done <- d.PromptClean("k3f9a2", "later", 1) }()
	select {
	case <-done:
		t.Fatal("PromptClean didn't wait for the held lock")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
