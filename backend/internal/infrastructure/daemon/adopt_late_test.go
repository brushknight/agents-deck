package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// The deck starts while tmux doesn't answer: its agents keep the status they
// were saved with, open questions too, and the ticks change nothing (even if
// one tick's own look succeeds) until Adopt has run on a listing that
// answered. Then it decides as usual: a session still there keeps its
// status, a gone one is exited.
func TestStartWhileTmuxDoesNotAnswer(t *testing.T) {
	tmuxtest.Own(t, "s") // never the deck's own server
	d, srv := wiredDaemon(t, "")
	oldLook := look
	t.Cleanup(func() { look = oldLook })
	long := time.Now().Add(-time.Hour)
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-ask001"), A: model.Agent{ID: "ask001", Title: "ask", Tool: "shell", Status: model.Waiting,
		Waiting: &model.Prompt{ID: "p1", Kind: "question", Title: "which one?"}}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-work01"), A: model.Agent{ID: "work01", Title: "work", Tool: "shell", Status: model.Running}})
	for _, id := range []string{"ask001", "work01"} {
		d.Store.Update(id, func(e *sessions.Entry) bool { e.A.StartedAt = long; return true })
	}
	status := func(id string) model.Status { e, _ := d.Store.Get(id); return e.A.Status }

	srv.listErr = errors.New("tmux timed out")
	d.Adopt()
	// A tick's own look sees no session, but Adopt hasn't run: nothing changes.
	look = func() tmux.State {
		return tmux.State{Running: true, Activity: map[string]time.Time{}, PaneTTYs: map[string]bool{}}
	}
	for n := 1; n <= 3; n++ {
		d.tick(n)
	}
	if a, w := status("ask001"), status("work01"); a != model.Waiting || w != model.Running {
		t.Fatalf("while tmux doesn't answer: ask %s, work %s", a, w)
	}
	if e, _ := d.Store.Get("ask001"); e.A.Waiting == nil || e.A.Lost {
		t.Fatalf("the question went away, or lost: %+v", e.A)
	}

	// tmux answers: ask001's session is there, work01's isn't.
	srv.mu.Lock()
	srv.listErr, srv.alive["a-ask001"] = nil, true
	srv.mu.Unlock()
	look = func() tmux.State {
		return tmux.State{Running: true, Activity: map[string]time.Time{"a-ask001": {}}, PaneTTYs: map[string]bool{}}
	}
	d.tick(4)
	if a, w := status("ask001"), status("work01"); a != model.Waiting || w != model.Exited {
		t.Fatalf("after tmux answered: ask %s, work %s", a, w)
	}
	if e, _ := d.Store.Get("ask001"); e.A.Waiting == nil {
		t.Fatal("the question went away once tmux answered")
	}
}
