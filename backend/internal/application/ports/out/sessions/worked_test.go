package sessions

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Time worked today is the time spent running since midnight: stretches
// that ended are added up, the one going on counts up to now, and a new day
// starts again from nothing.
func TestWorkedToday(t *testing.T) {
	day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	e := &Entry{}
	set := func(s model.Status, now time.Time) { // SetStatus with a clock
		e.endStretch(now)
		e.A.Status, e.A.StatusSince = s, now
	}

	// Running since yesterday evening: only today's part counts.
	e.A.Status, e.A.StatusSince = model.Running, day.Add(-2*time.Hour)
	if got := e.WorkedToday(at(0, 30)); got != 30*time.Minute {
		t.Fatalf("over midnight: %v", got)
	}
	set(model.Idle, at(1, 0))
	if got := e.WorkedToday(at(5, 0)); got != time.Hour {
		t.Fatalf("idle since 1:00: %v", got)
	}
	set(model.Running, at(9, 0))
	set(model.Waiting, at(9, 20)) // waiting on you isn't work
	set(model.Running, at(9, 50))
	if got := e.WorkedToday(at(10, 0)); got != time.Hour+30*time.Minute {
		t.Fatalf("running again: %v", got)
	}
	set(model.Exited, at(10, 10))
	if got := e.WorkedToday(at(23, 0)); got != time.Hour+40*time.Minute {
		t.Fatalf("ended: %v", got)
	}
	if got := e.WorkedToday(at(24+8, 0)); got != 0 {
		t.Fatalf("the next day: %v", got)
	}
	set(model.Running, at(24+8, 0))
	set(model.Idle, at(24+8, 5))
	if got := e.WorkedToday(at(24+9, 0)); got != 5*time.Minute || e.WorkDay != "2026-11-03" {
		t.Fatalf("the next day's work: %v %s", got, e.WorkDay)
	}
}
