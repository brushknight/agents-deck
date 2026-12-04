package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
)

// The rule on its own: running while the terminal keeps changing, idle once
// it has been quiet for quietAfter, and running again only for a run of
// changes, not for one keystroke or the tool's own start-up screen.
func TestHooklessStatus(t *testing.T) {
	t0 := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	newAgent := func() *store.Entry {
		e := &store.Entry{TmuxName: "a-cdx001"}
		e.A = model.Agent{ID: "cdx001", Tool: "codex", StartedAt: t0}
		e.SetStatus(model.Running)
		e.A.StatusSince = t0
		return e
	}
	sec := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }

	t.Run("quiet turns running into idle", func(t *testing.T) {
		e, r := newAgent(), &outputRun{}
		for s := 11; s <= 20; s++ { // working: a redraw every second
			r.see(sec(s))
			if hooklessStatus(e, r, sec(s)) || e.A.Status != model.Running {
				t.Fatalf("at %ds: %s, want running", s, e.A.Status)
			}
		}
		if hooklessStatus(e, r, sec(20).Add(quietAfter)) {
			t.Fatal("idle at exactly quietAfter: too early")
		}
		if !hooklessStatus(e, r, sec(21).Add(quietAfter)) || e.A.Status != model.Idle {
			t.Fatalf("after %s of quiet: %s, want idle", quietAfter, e.A.Status)
		}
	})

	t.Run("started but never worked", func(t *testing.T) {
		e, r := newAgent(), &outputRun{}
		r.see(sec(1)) // the start-up screen, then nothing
		if !hooklessStatus(e, r, sec(2).Add(quietAfter)) || e.A.Status != model.Idle {
			t.Fatalf("%s, want idle", e.A.Status)
		}
	})

	t.Run("a run of changes is a turn, one change is not", func(t *testing.T) {
		e, r := newAgent(), &outputRun{}
		e.SetStatus(model.Idle)
		e.A.StatusSince = sec(60)
		r.see(sec(70)) // a keystroke
		if hooklessStatus(e, r, sec(70)) {
			t.Fatal("one change made it running")
		}
		r.see(sec(80)) // another, much later: not a run
		r.see(sec(81))
		if hooklessStatus(e, r, sec(81)) {
			t.Fatal("two changes made it running")
		}
		r.see(sec(82))
		if !hooklessStatus(e, r, sec(82)) || e.A.Status != model.Running {
			t.Fatalf("three seconds of changes: %s, want running", e.A.Status)
		}
	})

	t.Run("a run that already ended is not a turn", func(t *testing.T) {
		e, r := newAgent(), &outputRun{}
		e.SetStatus(model.Idle)
		e.A.StatusSince = sec(60)
		for s := 70; s <= 73; s++ {
			r.see(sec(s))
		}
		if hooklessStatus(e, r, sec(90)) {
			t.Fatal("running for output that stopped 17 s ago")
		}
	})

	t.Run("start-up output is not a turn", func(t *testing.T) {
		e, r := newAgent(), &outputRun{}
		e.SetStatus(model.Idle)
		e.A.StatusSince = t0
		for s := 1; s <= 5; s++ {
			r.see(sec(s))
		}
		if hooklessStatus(e, r, sec(5)) {
			t.Fatal("the tool drawing its first screen made it running")
		}
	})

	t.Run("which agents", func(t *testing.T) {
		for _, c := range []struct {
			e    store.Entry
			want bool
		}{
			{store.Entry{A: model.Agent{Tool: "codex"}}, true},
			{store.Entry{A: model.Agent{Tool: "gemini"}}, true},
			{store.Entry{A: model.Agent{Tool: "claude"}}, false},                        // hooks
			{store.Entry{A: model.Agent{Tool: "shell"}}, false},                         // always idle
			{store.Entry{A: model.Agent{Tool: "codex"}, External: true}, false},         // the Codex app watcher's
			{store.Entry{A: model.Agent{Tool: "codex"}, Transcript: "/x.jsonl"}, false}, // a log says
			{store.Entry{A: model.Agent{Tool: "claude"}, Sim: true}, false},
		} {
			if got := hookless(&c.e); got != c.want {
				t.Errorf("%+v: %v, want %v", c.e.A.Tool, got, c.want)
			}
		}
	})
}

// End to end with a stand-in codex in a real tmux: it works (redraws a timer),
// finishes and sits at its prompt, works again, then quits. The deck shows
// running, idle, running and exited, each within a few seconds. A second one
// crashes mid-turn and shows exited.
func TestHooklessCodexInTmux(t *testing.T) {
	if _, err := exec.LookPath(tmux.Bin); err != nil {
		t.Skip("no tmux")
	}
	old, oldQuiet := tmux.Socket, quietAfter
	tmux.Socket, quietAfter = fmt.Sprintf("agentsdeck-test-q%d", os.Getpid()), 3*time.Second
	t.Cleanup(func() {
		exec.Command(tmux.Bin, "-L", tmux.Socket, "kill-server").Run()
		tmux.Socket, quietAfter = old, oldQuiet
	})
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	d := &Daemon{Store: store.New("", "test", "0"), Agentctl: "/bin/true"}

	// The stand-in: a turn redraws "Working (Ns)" every 0.3 s; between turns
	// it is quiet; touching go starts a turn, touching quit ends it with its
	// exit code.
	dir := t.TempDir()
	codex := filepath.Join(dir, "codex")
	script := `#!/bin/sh
ctl=$1
quit() { if [ -e "$ctl/quit" ]; then exit "$(cat "$ctl/quit")"; fi; }
turn() { i=0; while [ $i -lt $2 ]; do quit; printf '\r• Working (%ss)' $i; i=$((i+1)); sleep 0.3; done; printf '\n› '; }
turn x 12
while :; do
  quit
  if [ -e "$ctl/go" ]; then rm "$ctl/go"; turn x 40; fi
  if [ -e "$ctl/crash" ]; then printf '\r• Working'; exit 1; fi
  sleep 0.2
done
`
	if err := os.WriteFile(codex, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	start := func(name string) (string, string) {
		ctl := filepath.Join(dir, name)
		if err := os.MkdirAll(ctl, 0o700); err != nil {
			t.Fatal(err)
		}
		id := store.NewID()
		e := &store.Entry{TmuxName: "a-" + id}
		// Started long enough ago that its output counts as work, not start-up.
		e.A = model.Agent{ID: id, Tool: "codex", Cwd: dir, StartedAt: time.Now().Add(-time.Minute)}
		e.SetStatus(model.Running)
		d.Store.Add(e)
		if err := tmux.NewSession(e.TmuxName, dir, nil, []string{codex, ctl}); err != nil {
			t.Fatal(err)
		}
		return id, ctl
	}
	n := 0
	status := func(id string) model.Status {
		e, _ := d.Store.Get(id)
		return e.A.Status
	}
	waitFor := func(id string, want model.Status, within time.Duration) {
		t.Helper()
		end := time.Now().Add(within)
		for {
			n++
			d.tick(n)
			if s := status(id); s == want {
				return
			} else if time.Now().After(end) {
				t.Fatalf("still %s after %s, want %s", s, within, want)
			}
			time.Sleep(time.Second)
		}
	}
	touch := func(ctl, f, body string) {
		if err := os.WriteFile(filepath.Join(ctl, f), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	done, ctl := start("done")
	crashed, ctl2 := start("crashed")
	d.tick(0)
	if status(done) != model.Running {
		t.Fatalf("working: %s", status(done))
	}
	// The turn ends (after ~4 s) and the terminal goes quiet: idle.
	waitFor(done, model.Idle, 4*time.Second+quietAfter+3*time.Second)
	// A new turn: running again within a few seconds.
	touch(ctl, "go", "")
	waitFor(done, model.Running, 6*time.Second)
	// Codex quits mid-turn: exited at once, not running.
	touch(ctl, "quit", "0")
	waitFor(done, model.Exited, 3*time.Second)

	// The other one crashes: exited too.
	touch(ctl2, "crash", "")
	waitFor(crashed, model.Exited, 3*time.Second)
}
