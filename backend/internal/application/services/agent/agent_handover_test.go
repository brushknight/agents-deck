package agent

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// An agent resumed on the machine it was leaving, in the middle of its
// move: when the move ends it loses its moving mark and runs on as it is,
// not marked resumable nor its clock reset. One still ended gets both.
func TestMoveEndedLeavesAResumedAgentAsItIs(t *testing.T) {
	l, _, _ := newLifecycle(t)
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	l.Now = func() time.Time { return later }
	for _, id := range []string{"run", "end"} {
		l.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Title: id, Tool: "claude"}})
	}
	l.Store.Update("run", func(x *sessions.Entry) bool {
		x.A.Status, x.A.StatusSince, x.A.Resumable, x.MovingTo = model.Running, at, false, "studio"
		return true
	})
	l.Store.Update("end", func(x *sessions.Entry) bool {
		x.A.Status, x.A.StatusSince, x.A.Resumable, x.MovingTo = model.Exited, at, false, "studio"
		return true
	})

	l.MoveEnded("run", false)
	l.MoveEnded("end", false)

	run, _ := l.Store.Get("run")
	if run.MovingTo != "" || run.A.Resumable || !run.A.StatusSince.Equal(at) || run.A.Status != model.Running {
		t.Errorf("resumed agent after its move ended: moving %q, %+v", run.MovingTo, run.A)
	}
	end, _ := l.Store.Get("end")
	if end.MovingTo != "" || !end.A.Resumable || !end.A.StatusSince.Equal(later) {
		t.Errorf("ended agent after its move ended: moving %q, %+v", end.MovingTo, end.A)
	}
}
