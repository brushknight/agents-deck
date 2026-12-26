package demo

import (
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// The demo answers by the deck's own rule (agent.CheckTypedAnswer and
// agent.AfterAnswer), the one the daemon follows: an option whose label
// says no (agent.Declines) stops the agent, whatever kind of question it is, any
// other sends it back to work, and an option without a label is refused.
func TestDemoAnswersByTheDecksRule(t *testing.T) {
	q := &model.Prompt{ID: "p7", Kind: "question", Title: "keep the old schema?",
		Options: []model.Option{{Key: "1", Label: "yes, move on"}, {Key: "2", Label: "no, keep the old one"}, {Key: "3"},
			{Key: "5", Label: "Now"}, {Key: "6", Label: "No"}}}
	labels := map[string]string{"1": "yes, move on", "2": "no, keep the old one", "5": "Now", "6": "No"}
	for _, c := range []struct {
		key    string
		status model.Status
		err    error
	}{
		{"1", model.Running, nil},
		{"2", model.Idle, nil},
		{"3", model.Waiting, agent.ErrBadKey},
		{"4", model.Waiting, agent.ErrBadKey},
		{"5", model.Running, nil},
		{"6", model.Idle, nil},
	} {
		st := store.New(nil, "test", "0")
		w := *q
		st.Add(&sessions.Entry{A: model.Agent{ID: "s3h3ma", Tool: "claude", Status: model.Waiting, Waiting: &w}})
		d := &Demo{St: st}
		err := d.Answer("s3h3ma", "p7", c.key)
		e, _ := st.Get("s3h3ma")
		if !errors.Is(err, c.err) || (err == nil) != (c.err == nil) || e.A.Status != c.status {
			t.Errorf("key %s: %v, %s; want %v, %s", c.key, err, e.A.Status, c.err, c.status)
		}
		if c.err == nil && agent.Apply(model.Waiting, agent.AfterAnswer(labels[c.key], false)) != c.status {
			t.Errorf("key %s: the demo and the deck's rule disagree", c.key)
		}
	}
}

// A demo restart goes through its steps a restartStep apart: ended, then
// starting, then idle again.
func TestDemoRestartSteps(t *testing.T) {
	st := store.New(nil, "test", "0")
	st.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	var slept []time.Duration
	var seen []model.Status
	done := make(chan struct{})
	d := &Demo{St: st, Sleep: func(t time.Duration) {
		e, _ := st.Get("k3f9a2")
		slept, seen = append(slept, t), append(seen, e.A.Status)
	}}
	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Fatalf("restart: %+v", r)
	}
	go func() {
		for d.RestartStatus("k3f9a2").Result == model.RestartStarted {
			time.Sleep(time.Millisecond)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the restart never ended")
	}
	e, _ := st.Get("k3f9a2")
	if !slices.Equal(slept, []time.Duration{time.Second, time.Second, time.Second}) ||
		!slices.Equal(seen, []model.Status{model.Idle, model.Exited, model.Starting}) || e.A.Status != model.Idle {
		t.Errorf("slept %v, saw %v, now %s", slept, seen, e.A.Status)
	}
}

// While a demo agent's restart runs, a second one is refused, from Restart
// and from RestartIdle; once it ends, the agent can restart again.
func TestDemoRefusesASecondRestart(t *testing.T) {
	st := store.New(nil, "test", "0")
	st.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Tool: "claude", Status: model.Idle}})
	hold := make(chan struct{})
	d := &Demo{St: st, Sleep: func(time.Duration) { <-hold }}
	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Fatalf("first restart: %+v", r)
	}
	if r := d.Restart("k3f9a2", true, false); r.Result != model.RestartSkipped || r.Reason != "a restart is already under way" {
		t.Errorf("second restart: %+v", r)
	}
	for _, r := range d.RestartIdle(false) {
		if r.Result != model.RestartSkipped || r.Reason != "a restart is already under way" {
			t.Errorf("restart idle: %+v", r)
		}
	}
	close(hold)
	deadline := time.Now().Add(5 * time.Second)
	for d.RestartStatus("k3f9a2").Result == model.RestartStarted {
		if time.Now().After(deadline) {
			t.Fatal("the restart never ended")
		}
		time.Sleep(time.Millisecond)
	}
	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Errorf("restart after the first ended: %+v", r)
	}
}

// The demo deck reaches no real terminal, Keychain or file: a fleet at
// work, and every action on it, leave the data folder and the home folder
// empty and never run tmux, security or osascript.
func TestDemoDeckReachesNothingReal(t *testing.T) {
	home, user, bin := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	t.Setenv("HOME", user)
	ran := filepath.Join(bin, "ran")
	for _, tool := range []string{"tmux", "security", "osascript", "claude", "codex"} {
		script := "#!/bin/sh\necho " + tool + " \"$@\" >> " + ran + "\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldBin, oldSocket := tmux.Bin, tmux.Socket
	tmux.Bin, tmux.Socket = filepath.Join(bin, "tmux"), "agentsdeck-test-i06demo"+strconv.Itoa(os.Getpid())
	t.Cleanup(func() { tmux.Bin, tmux.Socket = oldBin, oldSocket })

	st := store.New(&memory.Agents{}, "test", "0")
	clock := time.Date(2026, 1, 12, 9, 0, 0, 0, time.UTC)
	d, err := LoadOn(st, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	d.Rand, d.Sleep = rand.New(rand.NewSource(7)), func(time.Duration) {}
	for i := range 200 {
		clock = clock.Add(3 * time.Second)
		d.Tick()
		if i%20 != 0 {
			continue
		}
		for _, e := range st.Entries() {
			id := e.A.ID
			if e.A.Waiting != nil {
				_ = d.Answer(id, e.A.Waiting.ID, e.A.Waiting.Options[0].Key)
			}
			_ = d.Prompt(id, "go on", false)
			_ = d.Type(id, "and then this")
			_ = d.Focus(id)
			_ = d.Interrupt(id)
			_ = d.Resume(id)
		}
	}
	d.RestartIdle(false)
	for _, e := range st.Entries() {
		d.Restart(e.A.ID, true, false)
	}
	deadline := time.Now().Add(5 * time.Second)
	for _, e := range st.Entries() {
		for d.RestartStatus(e.A.ID).Result == model.RestartStarted && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}
	st.Update("r3l34s", func(e *sessions.Entry) bool { e.A.Lost = true; return true })
	d.RestoreJSON(nil)
	for _, e := range st.Entries() {
		if d.RestartStatus(e.A.ID).Result == model.RestartDone && d.Transcript(e.A.ID) == "" {
			t.Errorf("%s: no stand-in transcript after a restart", e.A.ID)
		}
		_ = d.Dismiss(e.A.ID)
	}
	st.Flush()
	st.Close()

	for _, dir := range []string{home, user} {
		_ = filepath.WalkDir(dir, func(p string, de fs.DirEntry, err error) error {
			if p != dir {
				t.Errorf("the demo deck wrote %s", p)
			}
			return nil
		})
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("the demo deck ran:\n%s", b)
	}
}
