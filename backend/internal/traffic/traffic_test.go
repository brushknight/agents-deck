package traffic

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func testLog() (*Log, *clock) {
	c := &clock{t: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)} // a fake clock
	l := New()
	l.now = c.now
	return l, c
}

func TestPairs(t *testing.T) {
	l, c := testLog()
	l.Add(Event{From: "lead01", To: "eng001"})
	c.t = c.t.Add(2 * time.Hour) // the first one is older than an hour
	for range 3 {
		l.Add(Event{From: "lead01", To: "eng001"})
	}
	c.t = c.t.Add(time.Minute)
	l.Add(Event{From: "web", To: "eng001"})
	p := l.Pairs()
	if len(p) != 2 || p[0].From != "lead01" || p[0].Count1h != 3 || p[1].Count1h != 1 || !p[1].Last.Equal(c.t) {
		t.Fatalf("pairs: %+v", p)
	}
	// Two hours on, the pairs are still there with no count; a day on, gone.
	c.t = c.t.Add(2 * time.Hour)
	if p := l.Pairs(); len(p) != 2 || p[0].Count1h != 0 {
		t.Errorf("pairs after two hours: %+v", p)
	}
	c.t = c.t.Add(PairWindow)
	if p := l.Pairs(); len(p) != 0 {
		t.Errorf("pairs after a day: %+v", p)
	}
}

// A pair keeps at most HourMax times: the count stops there.
func TestHourMax(t *testing.T) {
	l, _ := testLog()
	for range HourMax + 20 {
		l.Add(Event{From: "a1", To: "b2"})
	}
	if p := l.Pairs(); len(p) != 1 || p[0].Count1h != HourMax {
		t.Fatalf("pairs: %+v", p)
	}
}

// The pairs are bounded: past MaxPairs, the one heard from longest ago goes.
func TestMaxPairs(t *testing.T) {
	l, c := testLog()
	for i := range MaxPairs + 5 {
		c.t = c.t.Add(time.Second)
		l.Add(Event{From: fmt.Sprintf("s%05d", i), To: "b2"})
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

func TestSubscribe(t *testing.T) {
	l, _ := testLog()
	ch, stop := l.Subscribe()
	l.Add(Event{From: "a1", To: "b2"})
	select {
	case e := <-ch:
		if e.To != "b2" || e.At.IsZero() {
			t.Errorf("event: %+v", e)
		}
	default:
		t.Fatal("no event")
	}
	stop()
	l.Add(Event{From: "a1", To: "b2"})
	select {
	case e := <-ch:
		t.Errorf("after stop: %+v", e)
	default:
	}
}
