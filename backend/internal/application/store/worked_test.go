package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The store answers by agent, keeps what removed agents worked today by
// their folder, and keeps the day's total across a restart.
func TestStoreToday(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "a1", Cwd: "/srv/harbor"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "a2", Cwd: "/srv/kestrel"}})
	s.Add(&sessions.Entry{A: model.Agent{ID: "a3", Cwd: "/srv/kestrel"}})
	now := time.Now()
	since := now.Add(-time.Minute)
	if dayOf(since) != dayOf(now) {
		t.Skip("too close to midnight")
	}
	for _, id := range []string{"a1", "a2"} {
		s.Update(id, func(e *sessions.Entry) bool {
			e.A.Status, e.A.StatusSince = model.Running, since
			e.WorkDay, e.Worked = dayOf(since), 0 // starts the day
			return true
		})
	}
	s.Update("a2", func(e *sessions.Entry) bool { e.SetStatus(model.Idle); return true })
	s.Flush()
	s.now = func() time.Time { return now }
	s.Remove("a1")

	agents, gone := s.Today(now)
	if agents["a1"] != 0 || agents["a2"] < 59*time.Second || agents["a3"] != 0 {
		t.Errorf("agents: %v", agents)
	}
	if gone["/srv/harbor"] != time.Minute || len(gone) != 1 {
		t.Errorf("gone: %v", gone)
	}
	if _, gone := s.Today(now.Add(24 * time.Hour)); len(gone) != 0 {
		t.Errorf("gone the next day: %v", gone)
	}

	again := New(fileAt(path), "test", "0")
	again.Load()
	if agents, _ := again.Today(now); agents["a2"] != s.entries["a2"].Worked {
		t.Errorf("after a restart: %v", agents)
	}
}
