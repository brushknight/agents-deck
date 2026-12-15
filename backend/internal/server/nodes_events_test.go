package server

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
)

// A machine's state changing on the notifier redraws the deck (its agents'
// reachable changed): RunNode hears the machines topic. An ask about a
// machine is not a state change and redraws nothing.
func TestMachineStateRedrawsTheDeck(t *testing.T) {
	fast(t)
	d, b, _, _, _ := pair(t)
	runNode(t, d)
	runNode(t, b)
	// Reachable is set by the links Run starts, so Run has taken its
	// timings before this test goes on (no race with fast's restore).
	waitFor(t, "attic reachable", 3*time.Second, func() bool { return reachable(d, "attic") })
	deck, stop := notifier.Subscribe(d.s.Notifier(), notifier.Deck)
	defer stop()
	quiet := func(within time.Duration) bool {
		select {
		case <-deck:
			return false
		case <-time.After(within):
			return true
		}
	}
	for !quiet(300 * time.Millisecond) { // RunNode's own start
	}

	notifier.Publish(d.s.Notifier(), notifier.Machines, notifier.Machine{Kind: "machine.ask", Machine: "attic"})
	if !quiet(300 * time.Millisecond) {
		t.Fatal("an ask redrew the deck")
	}
	notifier.Publish(d.s.Notifier(), notifier.Machines, notifier.Machine{Kind: "machines"})
	if quiet(3 * time.Second) {
		t.Fatal("a machine's state changed and the deck wasn't redrawn")
	}
}
