package server

import (
	"context"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/node"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

func state(d *deck, name string) node.State {
	for _, s := range d.s.Node.States() {
		if s.Name == name {
			return s
		}
	}
	return node.State{}
}

// On start, a machine reads connecting, never out of reach, until its first
// heartbeat answers: no grey flash on the other machine's tiles. Watch ticks
// are off (one an hour), so only the heartbeat itself ends connecting, and
// it tells the screens (event: machines).
func TestNoAwayBeforeTheFirstHeartbeat(t *testing.T) {
	fast(t)
	node.WatchEvery = time.Hour
	a, b, _, _, _ := pair(t)
	events, cancel := b.s.Node.Subscribe()
	defer cancel()
	a.s.Store.Add(&store.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Running}})
	if s := state(b, "studio"); !s.Connecting || !s.Reachable || !s.AwaySince.IsZero() {
		t.Fatalf("before the first heartbeat: %+v", s)
	}
	runNode(t, a)
	runNode(t, b)
	end := time.Now().Add(2 * time.Second)
	for {
		s := state(b, "studio")
		if !s.Reachable {
			t.Fatalf("out of reach before it was ever reached: %+v", s)
		}
		x, ok := remote(b, "k3f9a2")
		if ok && !x.Reachable {
			t.Fatalf("its agent greyed before the first heartbeat: %+v", x)
		}
		if ok && !s.Connecting {
			break // online, its agent there and reachable
		}
		if time.Now().After(end) {
			t.Fatalf("not online within 2 s: %+v", s)
		}
	}
	for {
		select {
		case e := <-events:
			if e.Kind == "machines" {
				return
			}
		case <-time.After(time.Second):
			t.Fatal("no machines event when connecting ended")
		}
	}
}

// A machine that doesn't answer reads connecting while the first heartbeat
// waits, then out of reach as soon as it gives up, not later. Calls to it
// wait in the outbox meanwhile.
func TestConnectingThenAway(t *testing.T) {
	fast(t)
	node.WatchEvery = time.Hour // only the heartbeat giving up ends connecting
	a, _, _, rb, _ := pair(t)
	rb.mu.Lock()
	rb.silent = true // accepts attic's connection, never answers
	rb.mu.Unlock()
	runNode(t, a)
	time.Sleep(node.AwayAfter / 4)
	if s := state(a, "attic"); !s.Connecting || !s.Reachable || !s.AwaySince.IsZero() {
		t.Fatalf("while the first heartbeat waits: %+v", s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, q, _, err := a.s.Node.Forward(ctx, "attic", "local", "POST", "/v1/agents/k3f9a2/prompt", []byte(`{}`)); err != nil || q == nil {
		t.Errorf("a call to a machine still connecting: queued %v, %v (want it waiting, not sent live)", q, err)
	}
	waitFor(t, "out of reach once the first heartbeat gives up", node.AwayAfter, func() bool {
		s := state(a, "attic")
		return !s.Connecting && !s.Reachable && !s.AwaySince.IsZero()
	})
}
