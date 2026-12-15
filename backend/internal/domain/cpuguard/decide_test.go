package cpuguard

import (
	"strings"
	"testing"
	"time"
)

// The guard's decision, one look at a time: thresholds, the gap to clear,
// the window, a changed limit, off and unreadable.
func TestDecide(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	on := Default() // limit 80, for 2m
	off := on
	off.On = false
	calm := Spell{}
	busy := Spell{Busy: true, Since: now.Add(-10 * time.Minute)}
	released := Spell{Busy: true, Released: true, Since: now.Add(-10 * time.Minute)}
	look := func(set Setting, window float64, windowOK bool, minute float64, minuteOK bool) Look {
		return Look{Now: now, Setting: set, Limit: 80, Available: true, Window: window, WindowOK: windowOK, Minute: minute, MinuteOK: minuteOK}
	}
	recheck := func(l Look, limit int) Look { l.Recheck, l.Limit = true, limit; return l }
	unread := func(l Look) Look { l.Available, l.Why = false, "no iostat"; return l }
	for _, c := range []struct {
		name   string
		in     Spell
		l      Look
		busy   bool
		rel    bool
		since  time.Time
		change string // a part of the line; "" for none
	}{
		{"calm, at the limit: stays calm", calm, look(on, 80, true, 80, true), false, false, time.Time{}, ""},
		{"calm, just over the limit: busy", calm, look(on, 80.1, true, 90, true), true, false, now.Add(-2 * time.Minute), "is busy: 80% of the CPU for 2m, over your limit of 80%"},
		{"calm, over but the window isn't there yet: calm", calm, look(on, 99, false, 99, true), false, false, time.Time{}, ""},
		{"calm, over with the guard off: calm", calm, look(off, 99, true, 99, true), false, false, time.Time{}, ""},
		{"calm, unreadable: calm, no line", calm, unread(look(on, 99, true, 99, true)), false, false, time.Time{}, ""},
		{"busy, the minute at the limit less the gap: stays busy", busy, look(on, 90, true, 70, true), true, false, busy.Since, ""},
		{"busy, the minute under the gap: calm", busy, look(on, 90, true, 69.9, true), false, false, time.Time{}, "calm again: 70% of the CPU for a minute, after 10 minutes busy"},
		{"busy, under but no minute yet: busy", busy, look(on, 50, true, 10, false), true, false, busy.Since, ""},
		{"busy, window under the limit, no recheck: still busy (hysteresis)", busy, look(on, 79, true, 75, true), true, false, busy.Since, ""},
		{"busy, the limit went up and the window is under it: calm", busy, recheck(look(on, 85, true, 85, true), 90), false, false, time.Time{}, "is under your limit, now 90%, after 10 minutes busy"},
		{"busy, the limit went up to exactly the window: calm", busy, recheck(look(on, 90, true, 90, true), 90), false, false, time.Time{}, "now 90%"},
		{"busy, the limit went up but the window is over it: busy", busy, recheck(look(on, 95, true, 95, true), 90), true, false, busy.Since, ""},
		{"busy, released, stays busy: still released", released, look(on, 90, true, 85, true), true, true, released.Since, ""},
		{"busy, released, then calm: release ends", released, look(on, 90, true, 10, true), false, false, time.Time{}, "calm again"},
		{"busy, turned off: calm, no line", released, look(off, 99, true, 99, true), false, false, time.Time{}, ""},
		{"busy, unreadable: calm, said", released, unread(look(on, 99, true, 99, true)), false, false, time.Time{}, "can't read the CPU (no iostat), so nothing is held"},
	} {
		got, line := Decide(c.in, c.l)
		if got.Busy != c.busy || got.Released != c.rel || (c.busy && !got.Since.Equal(c.since)) {
			t.Errorf("%s: %+v, want busy %v released %v since %v", c.name, got, c.busy, c.rel, c.since)
		}
		if (c.change == "") != (line == "") || !strings.Contains(line, c.change) {
			t.Errorf("%s: line %q, want %q", c.name, line, c.change)
		}
	}
}

// The window is the setting's: 1m, 2m or 5m back from now.
func TestDecideSinceIsTheWindow(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	for _, w := range []string{"1m", "2m", "5m"} {
		set := Default()
		set.For = w
		got, _ := Decide(Spell{}, Look{Now: now, Setting: set, Limit: 60, Available: true, Window: 61, WindowOK: true})
		if d, _ := time.ParseDuration(w); !got.Busy || !got.Since.Equal(now.Add(-d)) {
			t.Errorf("for %s: %+v", w, got)
		}
	}
}

func TestBusiest(t *testing.T) {
	day := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	p := Busiest(Peak{}, 40, day)
	if p.Percent != 40 || !p.At.Equal(day) {
		t.Fatalf("first: %+v", p)
	}
	if q := Busiest(p, 30, day.Add(time.Hour)); q != p {
		t.Errorf("a lower minute the same day replaced the peak: %+v", q)
	}
	if q := Busiest(p, 50, day.Add(time.Hour)); q.Percent != 50 {
		t.Errorf("a higher minute: %+v", q)
	}
	if q := Busiest(p, 10, day.Add(24*time.Hour)); q.Percent != 10 {
		t.Errorf("a new day starts again: %+v", q)
	}
}

func TestMinutes(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "1 minute", 89 * time.Second: "1 minute", 90 * time.Second: "2 minutes", 10 * time.Minute: "10 minutes"} {
		if got := Minutes(d); got != want {
			t.Errorf("Minutes(%v) = %q, want %q", d, got, want)
		}
	}
}
