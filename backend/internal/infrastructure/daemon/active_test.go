package daemon

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// Restore with ids brings back only those, keeps what they last did, and
// says why for an id it can't restore.
func TestRestoreSome(t *testing.T) {
	if _, err := exec.LookPath(tmux.Bin); err != nil {
		t.Skip("no tmux")
	}
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	tmuxtest.Own(t, "s")

	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	t.Cleanup(st.Close) // its delayed save is done before the folder goes
	d := &Daemon{Store: st, Agentctl: "/bin/true"}
	dir := t.TempDir()
	a, err := d.Create(controller.CreateOpts{Dir: dir, Tool: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.Create(controller.CreateOpts{Dir: dir, Tool: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if act := tmux.SessionActivity(); act["a-"+a].IsZero() {
		t.Fatalf("tmux gives no activity time: %v", act)
	}
	was := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	st.Update(a, func(e *sessions.Entry) bool { return e.MarkActive(was) })

	tmuxtest.EndServer(t, tmux.Socket)
	d.Adopt()
	res := d.Restore(a, "nosuch")
	if len(res) != 2 {
		t.Fatalf("results: %+v", res)
	}
	byID := map[string]agentsvc.RestoreResult{}
	for _, r := range res {
		byID[r.ID] = r
	}
	if r := byID[a]; r.Action != "relaunched" || r.Error != "" {
		t.Fatalf("restore %s: %+v", a, r)
	}
	if r := byID["nosuch"]; r.Action != "failed" || r.Error != "no such agent" {
		t.Fatalf("unknown id: %+v", r)
	}
	if e, _ := st.Get(b); !e.A.Lost {
		t.Fatal("an agent not named must stay lost")
	}
	if e, _ := st.Get(a); e.A.Lost || !e.A.LastActive.Equal(was) {
		t.Fatalf("restored agent: lost=%v last active %v (want %v kept)", e.A.Lost, e.A.LastActive, was)
	}
	if r := d.Restore(a); len(r) != 1 || r[0].Error != "not lost with the tmux server" {
		t.Fatalf("restoring a running agent: %+v", r)
	}
}

// Only tools without a transcript take tmux's output time, and not the
// output of starting up.
func TestTmuxActive(t *testing.T) {
	start := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	shell := sessions.Entry{A: model.Agent{Tool: "shell", StartedAt: start}}
	if tmuxActive(shell, start.Add(2*time.Second)) {
		t.Error("a shell's first prompt is not activity")
	}
	if !tmuxActive(shell, start.Add(time.Minute)) {
		t.Error("later output is")
	}
	if tmuxActive(sessions.Entry{A: model.Agent{Tool: "claude", StartedAt: start}}, start.Add(time.Hour)) {
		t.Error("Claude agents have a transcript")
	}
	if tmuxActive(shell, time.Time{}) {
		t.Error("no time from tmux")
	}
}

// herdr gives no times: an agent it reports working is active now.
func TestHerdrWorkingStampsActivity(t *testing.T) {
	e := &sessions.Entry{A: model.Agent{Status: model.Idle}}
	herdr.ApplyState(e, herdr.Agent{Status: "idle"}, "", "")
	if !e.A.LastActive.IsZero() {
		t.Fatal("idle on first sight says nothing about when")
	}
	herdr.ApplyState(e, herdr.Agent{Status: "working"}, "", "")
	if time.Since(e.A.LastActive) > time.Minute {
		t.Fatalf("working: last active %v", e.A.LastActive)
	}
}
