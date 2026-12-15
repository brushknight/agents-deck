package cpuguard

import (
	"fmt"
	"runtime"
	"time"
)

// Spell is the guard's busy spell: busy or calm, since when, and whether
// Send them now released what it held.
type Spell struct {
	Busy     bool
	Released bool
	Since    time.Time // when busy: when the CPU went over the limit
}

// Look is one look at the meter.
type Look struct {
	Now       time.Time
	Setting   Setting
	Limit     int    // the limit in use now
	Recheck   bool   // the limit changed since the last look
	Available bool   // the CPU can be read
	Why       string // when not
	// Window is the average over the setting's window; WindowOK is false
	// until the readings reach back that far.
	Window   float64
	WindowOK bool
	// Minute is the average over ClearFor, the same way.
	Minute   float64
	MinuteOK bool
}

// Decide is the guard's rule for one look: it enters busy when the average
// over the window is over the limit; it leaves busy when the last minute is
// ClearGap points under the limit, or, after the limit changed, when the
// window is no longer over the new one; with the guard off or the CPU not
// readable nothing is busy. It gives the spell after the look and the log
// line for a change ("" for none).
func Decide(s Spell, l Look) (Spell, string) {
	set := l.Setting
	switch {
	case s.Busy && (!set.On || !l.Available):
		// Off, or the CPU can't be read: nothing is ever held.
		s.Busy, s.Released = false, false
		if set.On {
			return s, "can't read the CPU (" + l.Why + "), so nothing is held"
		}
	case !set.On || !l.Available:
	case !s.Busy:
		if l.WindowOK && l.Window > float64(l.Limit) {
			s.Busy, s.Released, s.Since = true, false, l.Now.Add(-set.Window())
			return s, fmt.Sprintf("the %s is busy: %.0f%% of the CPU for %s, over your limit of %d%%", Machine(), l.Window, set.For, l.Limit)
		}
	default:
		// The limit went up: under it for the window, the computer is calm.
		if l.Recheck && l.WindowOK && l.Window <= float64(l.Limit) {
			change := fmt.Sprintf("the %s is calm again: %.0f%% of the CPU for %s is under your limit, now %d%%, after %s busy", Machine(), l.Window, set.For, l.Limit, Minutes(l.Now.Sub(s.Since)))
			s.Busy, s.Released = false, false
			return s, change
		}
		if l.MinuteOK && l.Minute < float64(l.Limit-ClearGap) {
			change := fmt.Sprintf("the %s is calm again: %.0f%% of the CPU for a minute, after %s busy", Machine(), l.Minute, Minutes(l.Now.Sub(s.Since)))
			s.Busy, s.Released = false, false
			return s, change
		}
	}
	return s, ""
}

// Peak is the busiest minute of the day so far.
type Peak struct {
	Percent float64   `json:"percent"`
	At      time.Time `json:"at"`
}

// Busiest is the day's peak after a minute's average at now: a new day
// starts again from it.
func Busiest(p Peak, minute float64, now time.Time) Peak {
	y, m, d := now.Date()
	py, pm, pd := p.At.Date()
	if minute > p.Percent || y != py || m != pm || d != pd {
		return Peak{Percent: minute, At: now}
	}
	return p
}

// Machine is what the computer is called in messages: "Mac" on macOS.
func Machine() string {
	if runtime.GOOS == "darwin" {
		return "Mac"
	}
	return "computer"
}

// Minutes is a duration in words, in whole minutes, "1 minute" at least.
func Minutes(d time.Duration) string {
	n := int(d.Round(time.Minute) / time.Minute)
	if n <= 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}
