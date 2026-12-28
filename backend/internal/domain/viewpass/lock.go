package viewpass

import "time"

// Attempts is what a machine keeps about one viewing machine's wrong
// passwords.
type Attempts struct {
	Wrong       int       `json:"wrong"`                // wrong passwords counted towards the next lock
	Locks       int       `json:"locks,omitempty"`      // locks in a row
	LockedUntil time.Time `json:"lockedUntil,omitzero"` // zero: not locked
	Last        time.Time `json:"last,omitzero"`        // the last wrong password
}

// wall is t on the wall clock alone. A time from time.Now also carries a
// monotonic reading, which Go compares first, and that one stops while the
// computer sleeps: a lock or a view measured with it would outlast its
// time by the length of the sleep.
func wall(t time.Time) time.Time { return t.Round(0) }

// Locked says whether the viewing machine is locked out at now, and until
// when.
func (a Attempts) Locked(now time.Time) (until time.Time, locked bool) {
	if wall(now).Before(wall(a.LockedUntil)) {
		return a.LockedUntil, true
	}
	return time.Time{}, false
}

// Left is how many wrong passwords are left before the next lock.
func (a Attempts) Left() int { return max(MaxTries-a.Wrong, 0) }

// halvings is how many whole HalfLifes passed at now without a wrong
// password: counted from the last one, or from the end of the last lock
// when that is later.
func halvings(last, lockedUntil, now time.Time) uint {
	quiet := wall(last)
	if wall(lockedUntil).After(quiet) {
		quiet = wall(lockedUntil)
	}
	if quiet.IsZero() || !wall(now).After(quiet) {
		return 0
	}
	return uint(min(wall(now).Sub(quiet)/HalfLife, 62))
}

// Failed notes a wrong password at now. The MaxTries-th locks the viewing
// machine out: for FirstLock, then twice as long each time, up to MaxLock.
// What was counted before is halved first for each HalfLife that passed
// without a wrong password. Nothing else takes it back: there is no
// "passed" for a right password, on purpose. Someone who guesses with a
// machine's certificate between its owner's own views would otherwise
// never be locked out.
func (a Attempts) Failed(now time.Time) (next Attempts, locked bool) {
	n := halvings(a.Last, a.LockedUntil, now)
	a.Wrong >>= n
	a.Locks >>= n
	a.Last = now
	a.Wrong++
	if a.Wrong < MaxTries {
		return a, false
	}
	a.LockedUntil = now.Add(lockFrom(FirstLock, a.Locks))
	a.Locks++
	a.Wrong = 0
	return a, true
}

// LockFor is how long the lock after locks earlier ones lasts.
func LockFor(locks int) time.Duration { return lockFrom(FirstLock, locks) }

func lockFrom(first time.Duration, locks int) time.Duration {
	d := first
	for range locks {
		if d >= MaxLock {
			break
		}
		d *= 2
	}
	return min(d, MaxLock)
}

// Budget is what a machine keeps about the wrong passwords of all viewing
// machines together. The lock of Attempts is per machine name, and a
// member of the workspace can bring in new names; this one doesn't care
// under which name a guess came.
type Budget struct {
	Recent      []time.Time `json:"recent,omitempty"`     // the wrong passwords of the last DayWindow
	Locks       int         `json:"locks,omitempty"`      // locks in a row
	LockedUntil time.Time   `json:"lockedUntil,omitzero"` // zero: viewing isn't locked
	Last        time.Time   `json:"last,omitzero"`        // the last wrong password
}

// Locked says whether viewing is locked for every machine at now, and
// until when.
func (b Budget) Locked(now time.Time) (until time.Time, locked bool) {
	if wall(now).Before(wall(b.LockedUntil)) {
		return b.LockedUntil, true
	}
	return time.Time{}, false
}

// within is how many of the wrong passwords kept are younger than window
// at now.
func (b Budget) within(window time.Duration, now time.Time) int {
	n := 0
	for _, t := range b.Recent {
		if wall(now).Sub(wall(t)) < window {
			n++
		}
	}
	return n
}

// Count is how many wrong passwords of the last TotalWindow count at now.
func (b Budget) Count(now time.Time) int { return b.within(TotalWindow, now) }

// CountDay is how many of the last DayWindow count at now.
func (b Budget) CountDay(now time.Time) int { return b.within(DayWindow, now) }

// Failed notes a wrong password at now, from whichever machine. The
// TotalTries-th within TotalWindow locks viewing for every machine, and so
// does the DayTries-th within DayWindow: for FirstTotalLock, then twice as
// long each time, up to MaxLock. A lock starts both counts again. The
// locks in a row are halved for each HalfLife without a wrong password,
// and by nothing else.
func (b Budget) Failed(now time.Time) (next Budget, locked bool) {
	b.Locks >>= halvings(b.Last, b.LockedUntil, now)
	recent := make([]time.Time, 0, DayTries)
	for _, t := range b.Recent {
		if wall(now).Sub(wall(t)) < DayWindow {
			recent = append(recent, t)
		}
	}
	if over := len(recent) - (DayTries - 1); over > 0 {
		recent = recent[over:] // never more kept than the slower count needs
	}
	b.Recent = append(recent, now)
	b.Last = now
	if b.Count(now) < TotalTries && len(b.Recent) < DayTries {
		return b, false
	}
	b.LockedUntil = now.Add(lockFrom(FirstTotalLock, b.Locks))
	b.Locks++
	b.Recent = nil
	return b, true
}

// Tries is everything a machine keeps about wrong view passwords: each
// viewing machine's, and the count across all of them.
type Tries struct {
	Machines map[string]Attempts `json:"machines"`
	All      Budget              `json:"all"`
	// Marks is kept here and not with the password, so that clearing the
	// password and setting it again doesn't take a mark away: like the
	// counts, only time does.
	Marks Marks `json:"marks,omitzero"`
}

// Marks says when a view password was last set without proving the one
// before it, and by whom ("local": a program on this computer, "web": the
// dashboard). The owner is told for ResetWarning after each.
type Marks struct {
	// Reset: a reset, which asks for nothing.
	Reset   time.Time `json:"reset,omitzero"`
	ResetBy string    `json:"resetBy,omitempty"`
	// First: a password set while none was, which turned viewing on.
	First   time.Time `json:"first,omitzero"`
	FirstBy string    `json:"firstBy,omitempty"`
}

// Fresh is m with only the marks the owner is still told about at now.
func (m Marks) Fresh(now time.Time) Marks {
	if m.Reset.IsZero() || wall(now).Sub(wall(m.Reset)) >= ResetWarning {
		m.Reset, m.ResetBy = time.Time{}, ""
	}
	if m.First.IsZero() || wall(now).Sub(wall(m.First)) >= ResetWarning {
		m.First, m.FirstBy = time.Time{}, ""
	}
	return m
}

// Ended says whether a view that started at opened and last read at last
// has ended at now, and why: "idle" or "ran out". By the wall clock, so
// the time a computer slept counts.
func Ended(opened, last, now time.Time) (why string, ended bool) {
	switch {
	case wall(now).Sub(wall(opened)) >= MaxLife:
		return EndedRanOut, true
	case wall(now).Sub(wall(last)) >= IdleTime:
		return EndedIdle, true
	}
	return "", false
}

// Why a view ended, as the audit log and the viewing machine say it.
const (
	EndedLeft     = "left"
	EndedIdle     = "idle"
	EndedRanOut   = "ran out"
	EndedByOwner  = "ended by the owner"
	EndedPassword = "password changed"
	EndedRemoved  = "machine removed"
	EndedScope    = "scope lowered"
	EndedReplaced = "opened again"
)
