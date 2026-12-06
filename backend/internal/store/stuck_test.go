package store

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

func TestSnapshotStuck(t *testing.T) {
	now := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	s := New("", "test", "0")
	s.now = func() time.Time { return now } // a fake clock
	s.Add(&Entry{A: model.Agent{ID: "w1", Status: model.Running}})
	s.Add(&Entry{A: model.Agent{ID: "i1", Status: model.Idle}})
	s.Update("w1", func(e *Entry) bool { e.A.StatusSince = now.Add(-31 * time.Minute); return true })
	s.Update("i1", func(e *Entry) bool { e.A.StatusSince = now.Add(-5 * time.Hour); return true })
	stuck := func() map[string]bool {
		out := map[string]bool{}
		for _, a := range s.Snapshot().Agents {
			out[a.ID] = a.Stuck
		}
		return out
	}
	if got := stuck(); got["w1"] || got["i1"] {
		t.Errorf("no StuckAfter: %v", got)
	}
	s.StuckAfter = func() time.Duration { return 30 * time.Minute }
	if got := stuck(); !got["w1"] || got["i1"] {
		t.Errorf("after 31 minutes working: %v", got)
	}
	if ids := s.stuckIDs(); len(ids) != 1 || ids[0] != "w1" {
		t.Errorf("stuck ids: %v", ids)
	}
	s.StuckAfter = func() time.Duration { return time.Hour }
	if got := stuck(); got["w1"] {
		t.Errorf("an hour's limit: %v", got)
	}
}
