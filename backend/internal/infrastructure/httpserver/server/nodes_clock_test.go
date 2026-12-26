package server

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// offsetClock is the system clock plus an offset the test steps: another
// machine whose clock is wrong.
type offsetClock struct {
	mu  sync.Mutex
	off time.Duration
}

func (c *offsetClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return time.Now().Add(c.off) }
func (c *offsetClock) set(d time.Duration) {
	c.mu.Lock()
	c.off = d
	c.mu.Unlock()
}

func skewOf(d *deck, name string) (deckfacts.PeerClock, bool) {
	for _, c := range d.s.Node.ClockSkews() {
		if c.Machine == name {
			return c, true
		}
	}
	return deckfacts.PeerClock{}, false
}

// Each machine measures the other's clock on its own heartbeat: attic's is
// stepped 2 minutes ahead, then 10, then put right.
func TestLinkMeasuresClockSkew(t *testing.T) {
	fast(t)
	a, b, _, _, _ := pair(t)
	attic := &offsetClock{}
	b.s.Node.SetClock(attic.now)
	run(t, a)
	run(t, b)
	waitFor(t, "both measured", 2*time.Second, func() bool {
		_, x := skewOf(a, "attic")
		_, y := skewOf(b, "studio")
		return x && y
	})
	if p := diagsvc.ClockProblemOf(a.s.Node.ClockSkews()); p != "" {
		t.Fatalf("clocks agree, yet: %q", p)
	}

	attic.set(2 * time.Minute)
	near := func(d *deck, name string, want time.Duration) func() bool {
		return func() bool {
			c, ok := skewOf(d, name)
			return ok && (c.Skew-want).Abs() < 2*time.Second
		}
	}
	waitFor(t, "studio sees attic 2 minutes ahead", 2*time.Second, near(a, "attic", 2*time.Minute))
	waitFor(t, "attic sees studio 2 minutes behind", 2*time.Second, near(b, "studio", -2*time.Minute))
	p := diagsvc.ClockProblemOf(a.s.Node.ClockSkews())
	if !strings.Contains(p, "attic's clock is 2 minutes ahead of this machine's") || !strings.Contains(p, "automatic date and time") {
		t.Fatalf("studio's clock problem: %q", p)
	}
	if p := diagsvc.ClockProblemOf(b.s.Node.ClockSkews()); !strings.Contains(p, "studio's clock is 2 minutes behind this machine's") {
		t.Fatalf("attic's clock problem: %q", p)
	}
	// Two minutes is inside clock.MaxAhead: studio's HLC moved up with attic's.
	if got := a.s.Node.HLC().Now(); got.Time().Before(time.Now().Add(time.Minute)) {
		t.Fatalf("studio's HLC %v didn't take in attic's clock", got)
	}

	// Ten minutes ahead: still measured and warned about, but studio's HLC
	// isn't dragged along.
	attic.set(10 * time.Minute)
	waitFor(t, "studio sees attic 10 minutes ahead", 2*time.Second, near(a, "attic", 10*time.Minute))
	if got := a.s.Node.HLC().Now(); got.Time().After(time.Now().Add(clock.MaxAhead)) {
		t.Fatalf("studio's HLC %v followed a clock 10 minutes ahead", got)
	}

	attic.set(0)
	waitFor(t, "the warning goes", 2*time.Second, func() bool { return diagsvc.ClockProblemOf(a.s.Node.ClockSkews()) == "" })
}
