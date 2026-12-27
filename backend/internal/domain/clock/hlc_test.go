package clock

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"
)

// stepped is a wall clock the test sets and steps, back as well as forward.
type stepped struct {
	mu sync.Mutex
	t  time.Time
}

func newStepped() *stepped { return &stepped{t: time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)} }

func (s *stepped) now() time.Time { s.mu.Lock(); defer s.mu.Unlock(); return s.t }
func (s *stepped) step(d time.Duration) {
	s.mu.Lock()
	s.t = s.t.Add(d)
	s.mu.Unlock()
}

func TestNowFollowsTheWallClock(t *testing.T) {
	w := newStepped()
	c := New("studio", w.now)
	a := c.Now()
	if a.Wall != w.now().UnixMilli() || a.Logical != 0 || a.Node != "studio" {
		t.Fatalf("first reading = %v, want the wall clock, logical 0", a)
	}
	w.step(time.Second)
	b := c.Now()
	if b.Wall != w.now().UnixMilli() || b.Logical != 0 || !a.Before(b) {
		t.Fatalf("after a second = %v, want the wall clock again", b)
	}
}

func TestNowNeverGoesBackWhenTheWallClockSteps(t *testing.T) {
	w := newStepped()
	c := New("studio", w.now)
	prev := c.Now()
	// Same millisecond, then NTP steps the clock back a minute: the counter
	// carries the order until the wall clock passes the old reading.
	for _, d := range []time.Duration{0, 0, -time.Minute, time.Second, 2 * time.Minute} {
		w.step(d)
		got := c.Now()
		if !prev.Before(got) {
			t.Fatalf("step %v: %v isn't after %v", d, got, prev)
		}
		prev = got
	}
	if prev.Logical != 0 || prev.Wall != w.now().UnixMilli() {
		t.Fatalf("once the wall clock passed the old reading: %v, want it again with logical 0", prev)
	}
}

func TestObserveIsLaterThanBoth(t *testing.T) {
	w := newStepped()
	c := New("studio", w.now)
	local := c.Now()
	for _, tc := range []struct {
		name   string
		remote Timestamp
	}{
		{"remote behind", Timestamp{Wall: local.Wall - 5000, Logical: 9, Node: "attic"}},
		{"same wall", Timestamp{Wall: local.Wall, Logical: 7, Node: "attic"}},
		{"remote ahead", Timestamp{Wall: local.Wall + 20_000, Logical: 3, Node: "attic"}},
	} {
		before := c.Now()
		got, err := c.Observe(tc.remote)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !tc.remote.Before(got) || !before.Before(got) || got.Node != "studio" {
			t.Fatalf("%s: %v isn't after remote %v and local %v", tc.name, got, tc.remote, before)
		}
	}
	// The clock stays ahead with the remote wall until its own catches up.
	if got := c.Now(); got.Wall != local.Wall+20_000 {
		t.Fatalf("after a remote reading 20 s ahead: %v, want its wall kept", got)
	}
}

func TestObserveRefusesAClockFarAhead(t *testing.T) {
	w := newStepped()
	c := New("studio", w.now)
	far := Timestamp{Wall: w.now().Add(MaxAhead + time.Second).UnixMilli(), Node: "attic"}
	got, err := c.Observe(far)
	if !errors.Is(err, ErrTooFarAhead) {
		t.Fatalf("err = %v, want ErrTooFarAhead", err)
	}
	if got.Wall != w.now().UnixMilli() {
		t.Fatalf("got %v: a clock far ahead must not drag this one along", got)
	}
	// Just inside the limit is taken in.
	near := Timestamp{Wall: w.now().Add(MaxAhead).UnixMilli(), Node: "attic"}
	if got, err := c.Observe(near); err != nil || got.Wall != near.Wall {
		t.Fatalf("at the limit: %v %v, want taken in", got, err)
	}
}

func TestCompareBreaksTiesOnTheName(t *testing.T) {
	a := Timestamp{Wall: 10, Logical: 1, Node: "attic"}
	b := Timestamp{Wall: 10, Logical: 1, Node: "studio"}
	if a.Compare(b) != -1 || b.Compare(a) != 1 || a.Compare(a) != 0 {
		t.Fatalf("ties: %d %d %d", a.Compare(b), b.Compare(a), a.Compare(a))
	}
	if !(Timestamp{Wall: 10, Logical: 2, Node: "attic"}).Before(Timestamp{Wall: 11, Node: "attic"}) {
		t.Fatal("wall first")
	}
	if !(Timestamp{Wall: 10, Logical: 1, Node: "zz"}).Before(Timestamp{Wall: 10, Logical: 2, Node: "aa"}) {
		t.Fatal("logical before name")
	}
}

func TestNowIsUniqueAcrossGoroutines(t *testing.T) {
	w := newStepped() // the wall clock stands still: only the counter moves
	c := New("studio", w.now)
	var mu sync.Mutex
	seen := map[Timestamp]bool{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				ts := c.Now()
				mu.Lock()
				if seen[ts] {
					t.Errorf("%v twice", ts)
				}
				seen[ts] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}

func TestSkew(t *testing.T) {
	sent := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)
	recv := sent.Add(200 * time.Millisecond)
	// The other machine answered at the midpoint by its clock, 2 minutes ahead.
	remote := sent.Add(100*time.Millisecond + 2*time.Minute)
	if got := Skew(sent, recv, remote); got != 2*time.Minute {
		t.Fatalf("skew = %v, want 2m", got)
	}
	if got := Skew(sent, recv, sent.Add(100*time.Millisecond-45*time.Second)); got != -45*time.Second {
		t.Fatalf("skew = %v, want -45s", got)
	}
}

func TestSkewed(t *testing.T) {
	for _, tc := range []struct {
		skew, rtt time.Duration
		was, want bool
	}{
		{10 * time.Second, 0, false, false},
		{WarnSkew, 0, false, false},
		{WarnSkew + time.Second, 0, false, true},
		{-2 * time.Minute, 0, false, true},
		{WarnSkew + time.Second, 4 * time.Second, false, false}, // within half the round trip
		// Once on, it stays on down to ClearSkew: no flapping around 30 s.
		{25 * time.Second, 0, true, true},
		{-25 * time.Second, 0, true, true},
		{ClearSkew, 0, true, false},
		{25 * time.Second, 0, false, false},
	} {
		if got := Skewed(tc.skew, tc.rtt, tc.was); got != tc.want {
			t.Errorf("Skewed(%v, %v, was %v) = %v, want %v", tc.skew, tc.rtt, tc.was, got, tc.want)
		}
	}
}

// A counter at its top never wraps to an earlier reading: the next one
// moves Wall on a millisecond.
func TestCounterFullMovesWallOn(t *testing.T) {
	w := newStepped()
	pt := w.now().UnixMilli()
	full := Timestamp{Wall: pt, Logical: math.MaxUint32, Node: "attic"}

	// Observe, same wall as ours and the remote's counter full.
	c := New("studio", w.now)
	got, err := c.Observe(full)
	if err != nil || !full.Before(got) || got.Wall != pt+1 || got.Logical != 0 {
		t.Fatalf("observe a full counter: %v %v, want %d+0", got, err, pt+1)
	}
	// Now, with our own counter full (the wall clock stands still).
	c = New("studio", w.now)
	last, err := c.Observe(Timestamp{Wall: pt + 50, Logical: math.MaxUint32 - 1, Node: "attic"})
	if err != nil || last.Wall != pt+50 || last.Logical != math.MaxUint32 {
		t.Fatalf("setup: %v", last)
	}
	next := c.Now()
	if !last.Before(next) || next.Wall != pt+51 || next.Logical != 0 {
		t.Fatalf("after a full counter: %v, want %d+0 after %v", next, pt+51, last)
	}
}

// Persist: a clock started again from the saved ceiling is later than every
// reading of the run before, though the wall clock stepped back and a clock
// ahead had been taken in. The ceiling is saved rarely, not per reading.
func TestPersistNeverGoesBackAcrossARestart(t *testing.T) {
	w := newStepped()
	var saved int64
	saves := 0
	save := func(c int64) error { saved = c; saves++; return nil }

	c := New("studio", w.now)
	c.Persist(0, save)
	var last Timestamp
	for range 100 { // 100 readings over 10 seconds: one save
		w.step(100 * time.Millisecond)
		last = c.Now()
	}
	if saves != 1 {
		t.Fatalf("%d saves for 10 seconds of readings, want 1", saves)
	}
	// A clock 4 minutes ahead is taken in: past the ceiling, saved again.
	far := Timestamp{Wall: w.now().Add(4 * time.Minute).UnixMilli(), Node: "attic"}
	if last, _ = c.Observe(far); saves != 2 || saved <= last.Wall {
		t.Fatalf("after a clock ahead: %d saves, ceiling %d, reading %v", saves, saved, last)
	}

	// Restart, with the wall clock stepped back an hour.
	w.step(-time.Hour)
	c2 := New("studio", w.now)
	c2.Persist(saved, save)
	if got := c2.Now(); !last.Before(got) {
		t.Fatalf("after the restart %v isn't after %v", got, last)
	}
	if a := c2.Ahead(); a < time.Hour {
		t.Fatalf("Ahead = %v after the wall clock stepped back an hour", a)
	}
}

func TestPersistKeepsTryingWhenASaveFails(t *testing.T) {
	w := newStepped()
	fail := true
	tries := 0
	c := New("studio", w.now)
	c.Persist(0, func(int64) error {
		tries++
		if fail {
			return errors.New("disk full")
		}
		return nil
	})
	c.Now()
	c.Now()
	fail = false
	c.Now()
	c.Now()
	if tries != 3 {
		t.Fatalf("%d tries, want 3 (two failed, then one that worked)", tries)
	}
}

func TestWords(t *testing.T) {
	for skew, want := range map[time.Duration]string{
		45 * time.Second:  "45 seconds ahead of this machine's",
		-2 * time.Minute:  "2 minutes behind this machine's",
		61 * time.Minute:  "61 minutes ahead of this machine's",
		-26 * time.Hour:   "26 hours behind this machine's",
		1 * time.Second:   "1 second ahead of this machine's",
		-90 * time.Second: "2 minutes behind this machine's",
	} {
		if got := Words(skew); got != want {
			t.Errorf("Words(%v) = %q, want %q", skew, got, want)
		}
	}
}

// A timestamp kept from before a restart, even an hour ahead of a wall
// clock that stepped back (or one from another machine), comes before
// every reading after Restore; an older one changes nothing.
func TestRestoreOrdersAfterWhatIsKept(t *testing.T) {
	w := newStepped()
	c := New("studio", w.now)
	kept := Timestamp{Wall: w.now().Add(time.Hour).UnixMilli(), Logical: 7, Node: "zz-attic"}
	c.Restore(kept)
	if got := c.Now(); !kept.Before(got) {
		t.Fatalf("after Restore(%v): %v", kept, got)
	}
	before := c.Now()
	c.Restore(Timestamp{Wall: w.now().UnixMilli(), Node: "attic"})
	if got := c.Now(); !before.Before(got) {
		t.Fatalf("an older Restore moved the clock back: %v then %v", before, got)
	}
}
