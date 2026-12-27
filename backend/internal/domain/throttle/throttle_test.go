package throttle

import (
	"testing"
	"time"
)

func TestEveryOncePerPeriodPerKey(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	e := Every{Period: time.Minute}
	if !e.Allow("a", t0) {
		t.Fatal("the first one turned down")
	}
	if e.Allow("a", t0.Add(59*time.Second)) {
		t.Fatal("a second one within the period went")
	}
	if !e.Allow("b", t0.Add(time.Second)) {
		t.Fatal("another key turned down")
	}
	if !e.Allow("a", t0.Add(time.Minute)) {
		t.Fatal("turned down after the period")
	}
	if !e.Allow("a", t0) {
		t.Fatal("turned down with the clock set back")
	}
}

func TestEveryCountsWhatItTurnedDown(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	e := Every{Period: time.Minute}
	if ok, n := e.AllowCount("a", t0); !ok || n != 0 {
		t.Fatalf("first: %v %d", ok, n)
	}
	for i := 1; i <= 3; i++ {
		if ok, n := e.AllowCount("a", t0.Add(time.Duration(i)*time.Second)); ok || n != 0 {
			t.Fatalf("within the period: %v %d", ok, n)
		}
	}
	if ok, n := e.AllowCount("a", t0.Add(time.Minute)); !ok || n != 3 {
		t.Fatalf("after the period: %v %d, want true 3", ok, n)
	}
}

func TestEveryForgetsAllAtMax(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	e := Every{Period: time.Hour, Max: 2}
	e.Allow("a", t0)
	e.Allow("b", t0)
	e.Allow("c", t0) // the cap: a and b are forgotten
	if !e.Allow("a", t0) {
		t.Fatal("a kept past the cap")
	}
	if len(e.last) > 2 {
		t.Fatalf("%d keys kept, cap 2", len(e.last))
	}
}

func TestDouble(t *testing.T) {
	for _, c := range []struct{ in, want time.Duration }{
		{0, time.Second}, {time.Second, 2 * time.Second}, {40 * time.Second, time.Minute}, {time.Minute, time.Minute},
	} {
		if got := Double(c.in, time.Second, time.Minute); got != c.want {
			t.Errorf("Double(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}
