package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// The cleanup of exited agents runs while an agent is being handed over,
// long past an exited agent's time: it stays on the board. Once the move
// fails, it stays its whole time again, counted from then, under the same
// id; only then does it go.
func TestCleanupKeepsAnAgentBeingMoved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	tmuxtest.Own(t, "k") // never the deck's own server
	oldLook := look
	t.Cleanup(func() { look = oldLook })
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{}}
	}

	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	long := time.Now().Add(-time.Hour)
	st.Add(&sessions.Entry{Session: sessions.Tmux("a-mv"), SessionID: "0b6c5e7a-1f2d-4c3b-9a8e-7d6c5b4a3f21", A: model.Agent{ID: "mv", Title: "shop api", Tool: "claude", Status: model.Exited,
		Resumable: true, StartedAt: long}})
	st.Add(&sessions.Entry{Session: sessions.Tmux("a-old"), A: model.Agent{ID: "old", Title: "done", Tool: "claude", Status: model.Exited, StartedAt: long}})
	for _, id := range []string{"mv", "old"} { // ended an hour ago, past the 10 minutes
		st.Update(id, func(e *sessions.Entry) bool { e.A.StartedAt, e.A.StatusSince = long, long; return true })
	}
	st.Update("mv", func(e *sessions.Entry) bool { e.MovingTo = "studio"; return true })
	d := &Daemon{Store: st, Agentctl: "/bin/true"}

	d.tick(1)
	if _, ok := st.Get("mv"); !ok {
		t.Fatal("the cleanup took an agent off the board in the middle of its move")
	}
	if _, ok := st.Get("old"); ok {
		t.Fatal("an exited agent past its time stayed (the cleanup didn't run)")
	}

	// The move failed: the agent stays, resumable, as the same agent.
	d.lifecycle().MoveEnded("mv", false)
	d.tick(2)
	e, ok := st.Get("mv")
	if !ok || !e.A.Resumable || e.MovingTo != "" || e.A.Title != "shop api" {
		t.Fatalf("after the move failed: %v %+v", ok, e.A)
	}
	if time.Since(e.A.StatusSince) > time.Minute {
		t.Error("its time on the board wasn't counted again from the move's end")
	}
}

// A deck that restarts gives each exited agent still within its time on
// the board the whole time again: one stopped for a move the restart cut
// stays while the machine it went to can still find it. One past its
// time, a running one and a lost one keep their clocks.
func TestRestartGivesExitedAgentsTheirWholeTime(t *testing.T) {
	home := t.TempDir()
	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	now := time.Now()
	ago := map[string]time.Duration{"recent": 8 * time.Minute, "past": time.Hour, "running": 8 * time.Minute, "lost": 8 * time.Minute}
	for id := range ago {
		status := model.Exited
		if id == "running" {
			status = model.Running
		}
		st.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Title: id, Tool: "claude", Status: status, Lost: id == "lost"}})
	}
	for id, d := range ago {
		st.Update(id, func(e *sessions.Entry) bool { e.A.StatusSince = now.Add(-d); return true })
	}
	d := &Daemon{Store: st}
	d.freshExitedClocks(now)
	for id, was := range ago {
		e, _ := st.Get(id)
		fresh := e.A.StatusSince.Equal(now)
		if fresh != (id == "recent") {
			t.Errorf("%s (exited %v ago): clock fresh=%v", id, was, fresh)
		}
	}
}
