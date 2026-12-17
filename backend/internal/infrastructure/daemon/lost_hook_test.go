package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// A tmux server that dies takes every agent in it: Claude agents too, though
// on the hang-up Claude Code runs its SessionEnd hook (exited) before the
// deck sees the server gone. All of them are lost with the server, so
// restore brings the Claude agents back on their conversations. One agent
// that quits by itself, the server ending after its last session, is not.
func TestClaudeAgentsEndedByTheirHookAreLostWithTmux(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	tmuxtest.Own(t, "h") // never the deck's own server
	oldLook := look
	t.Cleanup(func() { look = oldLook })

	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	long := time.Now().Add(-time.Hour)
	for _, a := range []model.Agent{
		{ID: "cl1", Tool: "claude", Status: model.Idle},
		{ID: "cl2", Tool: "claude", Status: model.Running},
		{ID: "sh1", Tool: "shell", Status: model.Idle},
	} {
		a.Title, a.StartedAt = a.ID, long
		st.Add(&sessions.Entry{Session: sessions.Tmux("a-" + a.ID), SessionID: "5e55a000-0000-4000-8000-00000000c" + a.ID, A: a})
		st.Update(a.ID, func(e *sessions.Entry) bool { e.A.StartedAt = long; return true })
	}
	d := &Daemon{Store: st, Agentctl: "/bin/true"}
	alive := tmux.State{Running: true, PaneTTYs: map[string]bool{},
		Activity: map[string]time.Time{"a-cl1": {}, "a-cl2": {}, "a-sh1": {}}}
	noServer := tmux.State{Activity: map[string]time.Time{}, PaneTTYs: map[string]bool{}}

	look = func() tmux.State { return alive }
	d.tick(1)
	// The server is killed: both Claude agents' SessionEnd hooks land first.
	for _, id := range []string{"cl1", "cl2"} {
		st.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Ended); return true })
	}
	look = func() tmux.State { return noServer }
	d.tick(2)
	for _, id := range []string{"cl1", "cl2", "sh1"} {
		if e, _ := st.Get(id); !e.A.Lost || e.A.Status != model.Exited {
			t.Errorf("%s: lost %v, %s; want lost with the server", id, e.A.Lost, e.A.Status)
		}
	}

	// One Claude agent quits (/exit): its session ends, and the server with
	// it. That's not a crash.
	st2 := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents2.json")}, "test", "0")
	st2.Add(&sessions.Entry{Session: sessions.Tmux("a-solo"), A: model.Agent{ID: "solo", Title: "solo", Tool: "claude", Status: model.Idle, StartedAt: long}})
	st2.Update("solo", func(e *sessions.Entry) bool { e.A.StartedAt = long; return true })
	d2 := &Daemon{Store: st2, Agentctl: "/bin/true"}
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{"a-solo": {}}}
	}
	d2.tick(1)
	st2.Update("solo", func(e *sessions.Entry) bool { e.Apply(agent.Ended); return true })
	look = func() tmux.State { return noServer }
	d2.tick(2)
	if e, _ := st2.Get("solo"); e.A.Lost {
		t.Error("an agent that quit by itself is called lost")
	}

	// Two restarts at once: both agents' old sessions have ended and their
	// new ones aren't there yet, so the server is gone for a moment. Agents
	// started in the last seconds haven't vanished.
	st3 := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents3.json")}, "test", "0")
	for _, id := range []string{"rs1", "rs2"} {
		st3.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Title: id, Tool: "claude", Status: model.Idle}})
		st3.Update(id, func(e *sessions.Entry) bool { e.A.StartedAt = long; return true })
	}
	d3 := &Daemon{Store: st3, Agentctl: "/bin/true"}
	look = func() tmux.State {
		return tmux.State{Running: true, PaneTTYs: map[string]bool{}, Activity: map[string]time.Time{"a-rs1": {}, "a-rs2": {}}}
	}
	d3.tick(1)
	for _, id := range []string{"rs1", "rs2"} {
		st3.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Launched); e.A.StartedAt = time.Now(); return true })
	}
	look = func() tmux.State { return noServer }
	d3.tick(2)
	for _, id := range []string{"rs1", "rs2"} {
		if e, _ := st3.Get(id); e.A.Lost {
			t.Errorf("%s: restarting, called lost", id)
		}
	}
}
