package clock

import (
	"errors"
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
		want      bool
	}{
		{10 * time.Second, 0, false},
		{WarnSkew, 0, false},
		{WarnSkew + time.Second, 0, true},
		{-2 * time.Minute, 0, true},
		{WarnSkew + time.Second, 4 * time.Second, false}, // within half the round trip
	} {
		if got := Skewed(tc.skew, tc.rtt); got != tc.want {
			t.Errorf("Skewed(%v, %v) = %v, want %v", tc.skew, tc.rtt, got, tc.want)
		}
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
