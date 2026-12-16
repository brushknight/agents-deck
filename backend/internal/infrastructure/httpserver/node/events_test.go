package node

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
)

// The link's events go on the deck's notifier (its machines topic), in
// order; with no notifier set they go nowhere, and nothing waits.
func TestEventsOnTheNotifier(t *testing.T) {
	m := &Manager{}
	m.lmu.Lock()
	m.publish(notifier.Machine{Kind: "machines"}) // no notifier yet: nobody hears, nothing breaks
	m.lmu.Unlock()

	hub := notifier.New()
	told, stop := notifier.Subscribe(hub, notifier.Machines)
	defer stop()
	m.SetNotifier(hub)
	m.lmu.Lock()
	m.publish(notifier.Machine{Kind: "machines"})
	m.publish(notifier.Machine{Kind: "machine.ask", Machine: "studio", Since: "2026-12-15T10:00:00Z"})
	m.lmu.Unlock()
	if e := <-told; e.Kind != "machines" {
		t.Fatalf("first: %+v", e)
	}
	if e := <-told; e.Kind != "machine.ask" || e.Machine != "studio" || e.Since == "" {
		t.Fatalf("second: %+v", e)
	}
	select {
	case e := <-told:
		t.Fatalf("one more: %+v", e)
	default:
	}
}
