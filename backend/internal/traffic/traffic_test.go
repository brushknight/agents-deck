package traffic

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func testLog(t *testing.T) (*Log, *clock) {
	c := &clock{t: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)} // a fake clock
	l := New()
	l.now = c.now
	return l, c
}

func TestRingAndPairs(t *testing.T) {
	l, c := testLog(t)
	for i := range RingSize + 20 {
		l.Add(Event{From: "lead01", To: "eng001", Kind: KindPrompt, Via: ViaMCP})
		if i == 0 {
			c.t = c.t.Add(2 * time.Hour) // the first one is older than an hour
		}
	}
	l.Add(Event{From: "web", To: "eng001", Kind: KindAnswer, Via: ViaWeb})
	if r := l.Recent(); len(r) != RingSize || r[len(r)-1].Kind != KindAnswer {
		t.Fatalf("ring: %d, last %+v", len(r), r[len(r)-1])
	}
	p := l.Pairs()
	if len(p) != 2 || p[0].From != "lead01" || p[0].Count1h != RingSize+19 || p[1].Count1h != 1 || !p[1].Last.Equal(c.t) {
		t.Fatalf("pairs: %+v", p)
	}
	// A day later the pairs are gone; the ring still has the last events.
	c.t = c.t.Add(25 * time.Hour)
	if p := l.Pairs(); len(p) != 0 {
		t.Errorf("pairs after a day: %+v", p)
	}
	if len(l.Recent()) != RingSize {
		t.Error("the ring emptied")
	}
}

func TestSubscribe(t *testing.T) {
	l, _ := testLog(t)
	ch, stop := l.Subscribe()
	l.Add(Event{From: "a1", To: "b2", Kind: KindInterrupt, Via: ViaDevice})
	select {
	case e := <-ch:
		if e.To != "b2" || e.At.IsZero() {
			t.Errorf("event: %+v", e)
		}
	default:
		t.Fatal("no event")
	}
	stop()
	l.Add(Event{From: "a1", To: "b2", Kind: KindInterrupt})
	select {
	case e := <-ch:
		t.Errorf("after stop: %+v", e)
	default:
	}
}

// The pairs are bounded: past MaxPairs, the one heard from longest ago goes.
func TestMaxPairs(t *testing.T) {
	l, c := testLog(t)
	for i := range MaxPairs + 5 {
		c.t = c.t.Add(time.Second)
		l.Add(Event{From: fmt.Sprintf("s%05d", i), To: "b2", Kind: KindPrompt})
	}
	p := l.Pairs()
	if len(p) != MaxPairs {
		t.Fatalf("pairs: %d", len(p))
	}
	for _, x := range p {
		if x.From < "s00005" {
			t.Errorf("an oldest pair kept: %s", x.From)
		}
	}
}
