package sessions

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// How long each agent worked today: the time it spent running, from the
// status changes (SetStatus). The store keeps the day's total of agents
// removed today (store/worked.go).

// midnight is the start of t's day, in t's time zone.
func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func dayOf(t time.Time) string { return t.Format(time.DateOnly) }

// running is how long the current stretch of running lasted today, up to now.
func (e *Entry) running(now time.Time) time.Duration {
	if e.A.Status != model.Running {
		return 0
	}
	from := e.A.StatusSince
	if m := midnight(now); from.Before(m) {
		from = m
	}
	if d := now.Sub(from); d > 0 {
		return d
	}
	return 0
}

// endStretch adds the stretch of running that ends now (the status changes)
// to the day's total.
func (e *Entry) endStretch(now time.Time) {
	d := e.running(now)
	if day := dayOf(now); e.WorkDay != day {
		e.WorkDay, e.Worked = day, 0
	}
	e.Worked += d
}

// WorkedToday is how long the agent has been running today, up to now.
func (e *Entry) WorkedToday(now time.Time) time.Duration {
	d := e.running(now)
	if e.WorkDay == dayOf(now) {
		d += e.Worked
	}
	return d
}
