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
	for _, c := range d.s.Node.ClockFacts().Peers {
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
	if p := diagsvc.ClockProblemOf(a.s.Node.ClockFacts()); p != "" {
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
	p := diagsvc.ClockProblemOf(a.s.Node.ClockFacts())
	if !strings.Contains(p, "attic's clock is 2 minutes ahead of this machine's") || !strings.Contains(p, "automatic date and time") {
		t.Fatalf("studio's clock problem: %q", p)
	}
	if p := diagsvc.ClockProblemOf(b.s.Node.ClockFacts()); !strings.Contains(p, "studio's clock is 2 minutes behind this machine's") {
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

	// Put right: the skew warning goes, but attic's readings made while it
	// was 10 minutes ahead stay ahead (an HLC never goes back), so studio
	// still refuses them and says so.
	attic.set(0)
	waitFor(t, "the skew warning goes", 2*time.Second, func() bool {
		c, ok := skewOf(a, "attic")
		return ok && !c.Skewed
	})
	if c, _ := skewOf(a, "attic"); c.Refused < 9*time.Minute {
		t.Fatalf("attic's readings, 10 minutes ahead, not refused: %+v", c)
	}
	if p := problemOf(a); !strings.Contains(p, "attic's clock readings are 10 minutes ahead") || strings.Contains(p, "attic's clock is") {
		t.Fatalf("studio's clock problem: %q", p)
	}
}

func problemOf(d *deck) string { return diagsvc.ClockProblemOf(d.s.Node.ClockFacts()) }

// A laptop starts with its date 3 hours ahead, then NTP puts it right. Its
// clock readings stay 3 hours ahead (an HLC never goes back), studio
// refuses them, and the wall clocks agree: both sides still say so.
func TestLinkSaysWhenReadingsAreRefused(t *testing.T) {
	fast(t)
	a, b, _, _, _ := pair(t)
	attic := &offsetClock{}
	attic.set(3 * time.Hour)
	b.s.Node.SetClock(attic.now)
	b.s.Node.HLC().Now() // a reading made while its date was wrong
	attic.set(0)         // NTP put it right
	run(t, a)
	run(t, b)
	waitFor(t, "studio refuses attic's readings", 2*time.Second, func() bool {
		c, ok := skewOf(a, "attic")
		return ok && c.Refused > clock.MaxAhead
	})
	if c, _ := skewOf(a, "attic"); c.Skewed {
		t.Fatalf("the wall clocks agree, yet skewed: %+v", c)
	}
	if p := problemOf(a); !strings.Contains(p, "attic's clock readings are 3 hours ahead of this machine's clock") {
		t.Fatalf("studio's clock problem: %q", p)
	}
	if p := problemOf(b); !strings.Contains(p, "this machine's clock readings are 3 hours ahead of its own clock") {
		t.Fatalf("attic's clock problem: %q", p)
	}
	if got := a.s.Node.HLC().Now(); got.Time().After(time.Now().Add(clock.MaxAhead)) {
		t.Fatalf("studio's clock %v followed attic's", got)
	}
}
