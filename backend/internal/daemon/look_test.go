package daemon

import (
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
)

// A tmux listing that failed (a timeout, a hiccup) exits no one: open
// questions stay, nothing bounces to idle. tmux answering that no server
// runs does exit them, lost with the server; a listing that keeps failing
// exits them too, but doesn't call them lost.
func TestFailedLookExitsNoOne(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	old := tmux.Socket
	tmux.Socket = fmt.Sprintf("agentsdeck-test-k%d", os.Getpid()) // never the deck's own server
	t.Cleanup(func() {
		if _, err := exec.LookPath(tmux.Bin); err == nil {
			exec.Command(tmux.Bin, "-L", tmux.Socket, "kill-server").Run()
		}
		tmux.Socket = old
	})
	oldLook := look
	t.Cleanup(func() { look = oldLook })

	st := store.New(filestore.AgentFile{Path: filepath.Join(home, "agents.json")}, "test", "0")
	long := time.Now().Add(-time.Hour)
	st.Add(&store.Entry{Session: store.Tmux("a-ask"), A: model.Agent{ID: "ask", Title: "ask", Tool: "shell", Status: model.Waiting,
		StartedAt: long, Waiting: &model.Prompt{ID: "p1", Kind: "question", Title: "which one?"}}})
	st.Add(&store.Entry{Session: store.Tmux("a-work"), A: model.Agent{ID: "work", Title: "work", Tool: "shell", Status: model.Running, StartedAt: long}})
	for _, id := range []string{"ask", "work"} { // started an hour ago, not being set up
		st.Update(id, func(e *store.Entry) bool { e.A.StartedAt = long; return true })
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
	look = func() tmux.State { return failed }
	for n := 14; n < 14+lookGrace; n++ {
		d.tick(n)
	}
	if a, w := statuses(); a != model.Exited || w != model.Exited {
		t.Fatalf("after %d failed listings in a row: ask %s, work %s", lookGrace, a, w)
	}
	// but not lost with the server (nor restored): it never said it was gone.
	if a, w := lost(); a || w {
		t.Fatalf("after %d failed listings in a row, called lost: ask %v, work %v", lookGrace, a, w)
	}
}
