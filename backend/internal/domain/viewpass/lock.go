package viewpass

import "time"

// Attempts is what a machine keeps about one viewing machine's wrong
// passwords.
type Attempts struct {
	Wrong       int       `json:"wrong"`                // wrong passwords since the last right one or the last lock
	Locks       int       `json:"locks,omitempty"`      // locks in a row
	LockedUntil time.Time `json:"lockedUntil,omitzero"` // zero: not locked
	Last        time.Time `json:"last,omitzero"`        // the last wrong password
}

// Locked says whether the viewing machine is locked out at now, and until
// when.
func (a Attempts) Locked(now time.Time) (until time.Time, locked bool) {
	if now.Before(a.LockedUntil) {
		return a.LockedUntil, true
	}
	return time.Time{}, false
}

// Left is how many wrong passwords are left before the next lock.
func (a Attempts) Left() int { return max(MaxTries-a.Wrong, 0) }

// Failed notes a wrong password at now. The MaxTries-th locks the viewing
// machine out: for FirstLock, then twice as long each time, up to MaxLock.
// After QuietTime without a wrong password, counted from the end of the
// last lock, the locks start at FirstLock again.
func (a Attempts) Failed(now time.Time) (next Attempts, locked bool) {
	quiet := a.Last // the quiet time starts when the last lock ended
	if a.LockedUntil.After(quiet) {
		quiet = a.LockedUntil
	}
	if !quiet.IsZero() && now.Sub(quiet) >= QuietTime {
		a.Locks, a.Wrong = 0, 0
	}
	a.Last = now
	a.Wrong++
	if a.Wrong < MaxTries {
		return a, false
	}
	a.LockedUntil = now.Add(LockFor(a.Locks))
	a.Locks++
	a.Wrong = 0
	return a, true
}

// LockFor is how long the lock after locks earlier ones lasts.
func LockFor(locks int) time.Duration {
	d := FirstLock
	for range locks {
		if d >= MaxLock {
			break
		}
		d *= 2
	}
	return min(d, MaxLock)
}

// Passed is the state after a right password: nothing counted.
func (Attempts) Passed() Attempts { return Attempts{} }

// Ended says whether a view that started at opened and last read at last
// has ended at now, and why: "idle" or "ran out".
func Ended(opened, last, now time.Time) (why string, ended bool) {
	switch {
	case now.Sub(opened) >= MaxLife:
		return EndedRanOut, true
	case now.Sub(last) >= IdleTime:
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
	EndedReplaced = "opened again"
)
