package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// A tmux listing that failed (a timeout, a hiccup, a hung server) exits no
// one, however long it lasts: open questions stay, nothing bounces to idle
// when tmux answers again. tmux answering that no server runs does exit
// them, lost with the server.
func TestFailedLookExitsNoOne(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	tmuxtest.Own(t, "k") // never the deck's own server
	oldLook := look
	t.Cleanup(func() { look = oldLook })

	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	long := time.Now().Add(-time.Hour)
	st.Add(&sessions.Entry{Session: sessions.Tmux("a-ask"), A: model.Agent{ID: "ask", Title: "ask", Tool: "shell", Status: model.Waiting,
		StartedAt: long, Waiting: &model.Prompt{ID: "p1", Kind: "question", Title: "which one?"}}})
	st.Add(&sessions.Entry{Session: sessions.Tmux("a-work"), A: model.Agent{ID: "work", Title: "work", Tool: "shell", Status: model.Running, StartedAt: long}})
	for _, id := range []string{"ask", "work"} { // started an hour ago, not being set up
		st.Update(id, func(e *sessions.Entry) bool { e.A.StartedAt = long; return true })
	}
	d := &Daemon{Store: st, Agentctl: "/bin/true"}
	lost := func() (bool, bool) {
		a, _ := st.Get("ask")
		w, _ := st.Get("work")
		return a.A.Lost, w.A.Lost
	}
	statuses := func() (model.Status, model.Status) {
		a, _ := st.Get("ask")
		w, _ := st.Get("work")
		return a.A.Status, w.A.Status
	}

	alive := tmux.State{Running: true, PaneTTYs: map[string]bool{},
		Activity: map[string]time.Time{"a-ask": {}, "a-work": {}}}
	failed := tmux.State{Failed: true, Activity: map[string]time.Time{}, PaneTTYs: map[string]bool{}}
	noServer := tmux.State{Activity: map[string]time.Time{}, PaneTTYs: map[string]bool{}}

	look = func() tmux.State { return alive }
	d.tick(1)
	look = func() tmux.State { return failed }
	for n := 2; n < 2+lookGrace-1; n++ {
		d.tick(n)
		if a, w := statuses(); a != model.Waiting || w != model.Running {
			t.Fatalf("tick %d after a failed listing: ask %s, work %s", n, a, w)
		}
	}
	if a, _ := st.Get("ask"); a.A.Waiting == nil {
		t.Fatal("the open question went away")
	}
	look = func() tmux.State { return alive }
	d.tick(10)
	look = func() tmux.State { return failed } // the failures count again from 0
	d.tick(11)
	if a, w := statuses(); a != model.Waiting || w != model.Running {
		t.Fatalf("a failed listing after a good one: ask %s, work %s", a, w)
	}

	// tmux answers that no server runs: nothing is alive.
	look = func() tmux.State { return noServer }
	d.tick(12)
	if a, w := statuses(); a != model.Exited || w != model.Exited {
		t.Fatalf("no server: ask %s, work %s", a, w)
	}
	if a, w := lost(); !a || !w {
		t.Fatalf("no server: not lost with it (ask %v, work %v)", a, w)
	}

	// A listing that keeps failing ends as no server does, after the grace.
	look = func() tmux.State { return alive }
	d.tick(13)
	if a, w := statuses(); a == model.Exited || w == model.Exited {
		t.Fatalf("back in tmux: ask %s, work %s", a, w)
	}
	if a, w := lost(); a || w {
		t.Fatalf("back in tmux, still lost: ask %v, work %v", a, w)
	}
	// A listing that keeps failing, far past the grace: nothing changes.
	st.Update("ask", func(e *sessions.Entry) bool {
		e.SetStatus(model.Waiting)
		e.A.Waiting = &model.Prompt{ID: "p1", Kind: "question", Title: "which one?"}
		return true
	})
	st.Update("work", func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
	look = func() tmux.State { return failed }
	for n := 14; n < 14+3*lookGrace; n++ {
		d.tick(n)
	}
	if a, w := statuses(); a != model.Waiting || w != model.Running {
		t.Fatalf("after %d failed listings in a row: ask %s, work %s", 3*lookGrace, a, w)
	}
	if a, _ := st.Get("ask"); a.A.Waiting == nil || a.A.Waiting.ID != "p1" {
		t.Fatal("the open question went away while tmux didn't answer")
	}
	// tmux answers again: they are as they were, question and all.
	look = func() tmux.State { return alive }
	d.tick(40)
	if a, w := statuses(); a != model.Waiting || w != model.Running {
		t.Fatalf("tmux back after an outage: ask %s, work %s", a, w)
	}
	if a, _ := st.Get("ask"); a.A.Waiting == nil || a.A.Waiting.ID != "p1" {
		t.Fatal("the open question went away after the outage")
	}
	if a, w := lost(); a || w {
		t.Fatalf("called lost after an outage: ask %v, work %v", a, w)
	}
}
