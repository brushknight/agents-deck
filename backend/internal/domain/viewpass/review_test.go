package viewpass

// Tests from the security review of "view another machine" (VA-01, VA-03,
// VA-05, VA-09): each was a proof of a weakness, and now holds the fix.

import (
	"bytes"
	"testing"
	"time"
	"unsafe"
)

// guessAll guesses whenever the machine isn't locked, for days, and says
// how many guesses that made.
func guessAll(a Attempts, start time.Time, days int) (guesses int, end Attempts) {
	now := start
	for now.Sub(start) < time.Duration(days)*24*time.Hour {
		if until, locked := a.Locked(now); locked {
			now = until
			continue
		}
		a, _ = a.Failed(now)
		guesses++
	}
	return guesses, a
}

// VA-03. The design: "about 40 guesses on the first day and 5 a day
// after". The ladder used to forget everything after one quiet day, so
// batches of 25 with a day's rest between them made 19 guesses a day for
// ever. Now only a HalfLife takes anything back, and no way of waiting
// beats guessing at every chance, which is MaxTries a day.
func TestTheLadderKeepsTheDailyBudget(t *testing.T) {
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	// Guessing at every chance: 40 in the first day and a half, then 5 a day.
	const days = 60
	all, _ := guessAll(Attempts{}, start, days)
	if all > 40+MaxTries*days {
		t.Errorf("%d guesses in %d days at every chance", all, days)
	}
	first, top := guessAll(Attempts{}, start, 2)
	if first > 45 {
		t.Errorf("%d guesses in the first two days", first)
	}
	for _, n := range []int{1, 7, 30} {
		if got, _ := guessAll(top, start.Add(48*time.Hour), n); got > MaxTries*(n+1) {
			t.Errorf("%d guesses in %d days once the locks are a day long", got, n)
		}
	}

	// The review's way: 25 guesses, sit the lock out, a quiet day, again.
	now, guesses := start, 0
	var a Attempts
	for now.Sub(start) < days*24*time.Hour {
		for batch := 0; batch < 5; batch++ {
			if until, locked := a.Locked(now); locked {
				now = until
			}
			for n := 0; n < MaxTries; n++ {
				a, _ = a.Failed(now)
				guesses++
			}
		}
		until, _ := a.Locked(now)
		now = until.Add(24 * time.Hour)
	}
	if perDay := float64(guesses) / (now.Sub(start).Hours() / 24); perDay > 6 {
		t.Errorf("batches with a quiet day between them: %.1f guesses a day", perDay)
	}

	// Waiting for the half-life is worse than not waiting: every quiet
	// week costs a week of guesses and buys back less.
	for _, weeks := range []int{1, 2, 4, 8} {
		wait := time.Duration(weeks) * HalfLife
		at := start.Add(48 * time.Hour)
		steady, _ := guessAll(top, at, weeks*7+30)
		until, _ := top.Locked(at)
		waited, _ := guessAll(top, until.Add(wait), 30)
		if waited >= steady {
			t.Errorf("waiting %d weeks: %d guesses, against %d without waiting", weeks, waited, steady)
		}
	}

	// Four wrong passwords a day used to never lock. Now the count stays,
	// and the second day's first one locks.
	a, now = Attempts{}, start
	for n := 0; n < MaxTries-1; n++ {
		var locked bool
		if a, locked = a.Failed(now); locked {
			t.Fatalf("locked at wrong password %d", n+1)
		}
	}
	if _, locked := a.Failed(now.Add(24 * time.Hour)); !locked {
		t.Error("the fifth wrong password, a day after the first four, doesn't lock")
	}
}

// The half-life itself: a week without a wrong password halves the count
// and the locks in a row, counted from the end of the last lock.
func TestHalfLife(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	a := Attempts{Wrong: 4, Locks: 8, Last: now, LockedUntil: now.Add(MaxLock)}
	for _, c := range []struct {
		after        time.Duration
		wrong, locks int // before the new wrong password is counted
	}{
		{MaxLock + HalfLife - time.Second, 4, 8},
		{MaxLock + HalfLife, 2, 4},
		{MaxLock + 2*HalfLife, 1, 2},
		{MaxLock + 3*HalfLife, 0, 1},
		{MaxLock + 4*HalfLife, 0, 0},
		{MaxLock + 400*HalfLife, 0, 0},
	} {
		next, locked := a.Failed(now.Add(c.after))
		want := Attempts{Wrong: c.wrong + 1, Locks: c.locks}
		if want.Wrong == MaxTries {
			want.Wrong, want.Locks = 0, want.Locks+1
		}
		if next.Wrong != want.Wrong || next.Locks != want.Locks || locked != (c.wrong+1 == MaxTries) {
			t.Errorf("after %v: %+v locked=%v, want wrong=%d locks=%d", c.after, next, locked, want.Wrong, want.Locks)
		}
	}
}

// VA-01. The count across all viewing machines: TotalTries wrong passwords
// within TotalWindow lock viewing for everyone, whatever names they came
// under. The locks double up to MaxLock, so at most TotalTries a day get
// through in the long run.
func TestBudgetAcrossMachines(t *testing.T) {
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	var b Budget
	now := start
	for n := 1; n < TotalTries; n++ {
		var locked bool
		if b, locked = b.Failed(now); locked || b.Count(now) != n {
			t.Fatalf("wrong password %d: locked=%v count=%d", n, locked, b.Count(now))
		}
	}
	// Spread wider than the window, they don't add up.
	if spread, locked := b.Failed(now.Add(TotalWindow)); locked || spread.Count(now.Add(TotalWindow)) != 1 {
		t.Errorf("a wrong password an hour later: locked=%v count=%d", locked, spread.Count(now.Add(TotalWindow)))
	}
	b, locked := b.Failed(now)
	until, is := b.Locked(now)
	if !locked || !is || !until.Equal(now.Add(FirstTotalLock)) {
		t.Fatalf("wrong password %d: locked=%v until=%v", TotalTries, locked, until)
	}
	if _, is := b.Locked(until); is {
		t.Error("still locked when the lock is over")
	}
	// As many as fit, for 30 days.
	guesses := TotalTries
	for now.Sub(start) < 30*24*time.Hour {
		if until, locked := b.Locked(now); locked {
			now = until
			continue
		}
		b, _ = b.Failed(now)
		guesses++
	}
	if guesses > 5*TotalTries+30*TotalTries {
		t.Errorf("%d guesses in 30 days from all machines together", guesses)
	}
	if len(b.Recent) > TotalTries {
		t.Errorf("%d times kept", len(b.Recent))
	}
}

// asleep is t as the clock reads it after the computer slept for d: the
// wall clock moved on, the monotonic reading did not (Go's monotonic clock
// stops during sleep on macOS and Linux, golang/go#24595). time.Time is
// {wall uint64; ext int64; loc}: with a monotonic reading, ext is that
// reading in nanoseconds.
func asleep(t time.Time, d time.Duration) time.Time {
	later := t.Add(d)
	type raw struct {
		wall uint64
		ext  int64
		loc  *time.Location
	}
	(*raw)(unsafe.Pointer(&later)).ext -= int64(d)
	return later
}

// VA-05. A view's times and a lock's are read on the wall clock, so the
// hours a computer slept count.
func TestSleepCounts(t *testing.T) {
	start := time.Now() // with a monotonic reading
	woke := asleep(start, 3*time.Hour)
	if woke.Sub(start) >= time.Minute {
		t.Skip("this Go compares the wall clock already")
	}
	if why, ended := Ended(start, start, woke); !ended || why != EndedRanOut {
		t.Errorf("a view opened before a 3 hour sleep: %q ended=%v", why, ended)
	}
	if why, ended := Ended(start, start, asleep(start, 20*time.Minute)); !ended || why != EndedIdle {
		t.Errorf("a view idle over a 20 minute sleep: %q ended=%v", why, ended)
	}
	a := Attempts{LockedUntil: start.Add(time.Hour)}
	if _, locked := a.Locked(woke); locked {
		t.Error("a 1 hour lock is still on after a 3 hour sleep")
	}
	b := Budget{LockedUntil: start.Add(time.Hour), Recent: []time.Time{start}}
	if _, locked := b.Locked(woke); locked || b.Count(woke) != 0 {
		t.Error("the lock for all machines doesn't count the sleep")
	}
}

// VA-09. The machine asked picks the salt and the round count. A viewing
// machine used to answer from 100,000 rounds, a sixth of what every kept
// verifier uses, and with a salt of any length. Now it makes no proof
// under Iterations, and none for a salt that isn't SaltBytes long.
func TestNoProofUnderTheKeptRounds(t *testing.T) {
	if MinIterations < Iterations {
		t.Fatalf("a viewer answers %d rounds, a verifier is kept at %d", MinIterations, Iterations)
	}
	e := Exchange{Viewer: "studio", ViewerCA: "bb:22", Target: "garage", TargetCA: "aa:11",
		ViewerNonce: make([]byte, NonceBytes), TargetNonce: make([]byte, NonceBytes),
		Salt: bytes.Repeat([]byte{7}, SaltBytes), Iter: Iterations}
	if _, _, err := Proof("correct horse battery", e); err != nil {
		t.Fatalf("a challenge as every machine makes it: %v", err)
	}
	for name, change := range map[string]func(*Exchange){
		"a sixth of the rounds": func(e *Exchange) { e.Iter = 100_000 },
		"one round fewer":       func(e *Exchange) { e.Iter = Iterations - 1 },
		"no rounds":             func(e *Exchange) { e.Iter = 0 },
		"a short salt":          func(e *Exchange) { e.Salt = e.Salt[:SaltBytes-1] },
		"a long salt":           func(e *Exchange) { e.Salt = make([]byte, 4*SaltBytes) },
		"no salt":               func(e *Exchange) { e.Salt = nil },
	} {
		bad := e
		change(&bad)
		if _, _, err := Proof("correct horse battery", bad); err == nil {
			t.Errorf("%s: a proof was made", name)
		}
	}
	// A kept verifier of another salt size, or under the floor, checks nothing.
	v, err := NewVerifier("correct horse battery", e.Salt, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	low := v
	low.Iter = 100_000
	long := v
	long.Salt = make([]byte, SaltBytes+1)
	if low.Valid() || long.Valid() {
		t.Error("a verifier under the floor, or with another salt size, counts as one")
	}
	if _, err := NewVerifier("correct horse battery", make([]byte, SaltBytes+1), time.Unix(0, 0)); err == nil {
		t.Error("a verifier was made with a salt of another size")
	}
}

// Not a finding, a number: what one offline guess against a stolen
// view-password.json costs on this computer's one core. The rule checks a
// password's length and nothing else.
func TestOfflineGuessCost(t *testing.T) {
	salt := make([]byte, SaltBytes)
	v, err := NewVerifier("correct horse battery", salt, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	const n = 3
	start := time.Now()
	for i := 0; i < n; i++ {
		_, server, err := keys("guess number "+string(rune('a'+i)), v.Salt, v.Iter)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(server, v.ServerKey) {
			t.Fatal("guessed")
		}
	}
	per := time.Since(start) / n
	t.Logf("one offline guess at %d rounds: %v on one core here", v.Iter, per.Round(time.Millisecond))
}

// R-1 of the recheck. 19 wrong passwords an hour never reached the count
// of 20 within an hour: 456 a day under new names, and no lock. The slower
// count stops that at DayTries within a day.
func TestJustUnderTheHourlyCountIsLockedByTheDay(t *testing.T) {
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	var b Budget
	wrong, lockedAt := 0, time.Time{}
	for hour := 0; hour < 24 && lockedAt.IsZero(); hour++ {
		for i := 0; i < TotalTries-1; i++ {
			now := start.Add(time.Duration(hour)*time.Hour + time.Duration(i)*time.Minute)
			if _, locked := b.Locked(now); locked {
				t.Fatalf("locked at %s before a lock was set", now)
			}
			var locked bool
			b, locked = b.Failed(now)
			wrong++
			if locked {
				lockedAt = now
				break
			}
		}
	}
	if wrong != DayTries || lockedAt.IsZero() {
		t.Fatalf("%d wrong passwords at %d an hour, locked at %v: want a lock at the %dth", wrong, TotalTries-1, lockedAt, DayTries)
	}
	if until, locked := b.Locked(lockedAt.Add(time.Minute)); !locked || !until.Equal(lockedAt.Add(FirstTotalLock)) {
		t.Fatalf("the lock: %v %v", until, locked)
	}
	// A week of it: far under what 19 an hour gave (3,192).
	b, wrong = Budget{}, 0
	for m := 0; m < 7*24*60; m += 3 {
		now := start.Add(time.Duration(m) * time.Minute)
		if _, locked := b.Locked(now); locked {
			continue
		}
		b, _ = b.Failed(now)
		wrong++
	}
	if wrong > 7*DayTries {
		t.Errorf("%d wrong passwords got through in a week, over %d", wrong, 7*DayTries)
	}
	// One machine alone can't reach it: its own locks give it under
	// DayTries in any day (about 40 in the first).
	var a Attempts
	mine := 0
	for m := 0; m < 24*60; m++ {
		now := start.Add(time.Duration(m) * time.Minute)
		if _, locked := a.Locked(now); locked {
			continue
		}
		a, _ = a.Failed(now)
		mine++
	}
	if mine >= DayTries {
		t.Errorf("one machine alone makes %d wrong tries in a day: it would lock the others out", mine)
	}
	// The wrong passwords kept never grow past what the count needs.
	b = Budget{}
	for i := 0; i < 500; i++ {
		b, _ = b.Failed(start.Add(time.Duration(i) * 40 * time.Minute))
		if len(b.Recent) >= DayTries {
			t.Fatalf("%d kept", len(b.Recent))
		}
	}
}
