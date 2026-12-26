package server

import (
	"slices"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

func machineOf(d *deck, name string) node.Machine {
	x, _ := d.s.Node.Get(name)
	return x
}

// studio announces two addresses; attic keeps them. The one attic uses goes
// away: attic dials every address it has at once and carries on at the
// other, which it then keeps as the address that answered last.
func TestLinkFindsAMovedMachine(t *testing.T) {
	fast(t)
	a, b, ra, _, _ := pair(t)
	ra2 := newRelay(t, a.addr) // studio's second address (another network)
	a.s.Node.Announce = func() []string { return []string{ra.addr, ra2.addr} }
	run(t, a)
	run(t, b)
	waitFor(t, "attic keeps what studio announced", 2*time.Second, func() bool {
		return slices.Equal(machineOf(b, "studio").Announced, []string{ra.addr, ra2.addr})
	})
	if x := machineOf(b, "studio"); x.Address != ra.addr || !slices.Equal(x.Known, []string{ra.addr}) {
		t.Fatalf("before the move: %+v", x)
	}

	ra.down() // the first address is gone for good
	waitFor(t, "attic reaches studio at its other address", 3*time.Second, func() bool {
		return reachable(b, "studio") && machineOf(b, "studio").Address == ra2.addr
	})
	if x := machineOf(b, "studio"); !slices.Equal(x.Known, []string{ra2.addr, ra.addr}) {
		t.Fatalf("known after the move: %v", x.Known)
	}
}

// An address that never answers (a network that is gone) doesn't hold up
// the one that does: attic is told studio's address changed to one that is
// dead, and finds studio at the address studio announced, at once.
func TestLinkDialsEveryAddressTogether(t *testing.T) {
	fast(t)
	a, b, ra, _, _ := pair(t)
	a.s.Node.Announce = func() []string { return []string{ra.addr} }
	run(t, a)
	run(t, b)
	waitFor(t, "attic keeps what studio announced", 2*time.Second, func() bool {
		return slices.Equal(machineOf(b, "studio").Announced, []string{ra.addr})
	})
	dead := newRelay(t, a.addr)
	dead.mu.Lock()
	dead.silent = true // accepts, never answers: a dial to it waits out its timeout
	dead.mu.Unlock()
	_ = b.s.Node.SetAddress("studio", dead.addr)
	waitFor(t, "attic is back at the announced address", 2*time.Second, func() bool {
		return machineOf(b, "studio").Address == ra.addr
	})
	if x := machineOf(b, "studio"); !slices.Equal(x.Known, []string{ra.addr, dead.addr}) {
		t.Fatalf("known: %v", x.Known)
	}
	if !reachable(b, "studio") {
		t.Fatal("studio out of reach")
	}
}
