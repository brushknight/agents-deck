package agent

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A restart holds the agent from its check until Claude is started again:
// an action sent meanwhile waits for that, not for Claude to come back.
func TestRestartHoldsTheAgentUntilStarted(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "k3f9a2", sessA)
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	send, start := rsSend, rsNew
	acted := make(chan struct{})
	rsSend = func(name, literal string, keys ...string) error {
		go func() {
			d.agents.Lock("k3f9a2")()
			note("action")
			close(acted)
		}()
		time.Sleep(50 * time.Millisecond)
		note("exit")
		return send(name, literal, keys...)
	}
	rsNew = func(name, dir string, env, argv []string) error {
		note("started")
		return start(name, dir, env, argv)
	}
	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Fatalf("restart: %+v", r)
	}
	select {
	case <-acted:
	case <-time.After(2 * time.Second):
		t.Fatal("the action never got the agent")
	}
	if r := waitRestartDone(t, d, "k3f9a2"); r.Result != model.RestartDone {
		t.Fatalf("result %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, " ") != "exit started action" {
		t.Fatalf("order %q", order)
	}
}

// Once Claude is started again, the restart lets go of the agent: an action
// sent meanwhile runs while the restart still waits for Claude to come up.
func TestRestartLetsGoOnceStarted(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "k3f9a2", sessA)
	acted := make(chan struct{})
	start, has := rsNew, rsHas
	var once sync.Once
	var started atomic.Bool
	waited := false
	rsNew = func(name, dir string, env, argv []string) error {
		started.Store(true)
		go func() {
			d.agents.Lock("k3f9a2")()
			close(acted)
		}()
		return start(name, dir, env, argv)
	}
	rsHas = func(name string) bool { // the wait for Claude: it comes up after the action
		if !started.Load() {
			return has(name)
		}
		once.Do(func() {
			select {
			case <-acted:
			case <-time.After(time.Second):
				waited = true
			}
		})
		return has(name)
	}
	d.Restart("k3f9a2", false, false)
	waitRestartDone(t, d, "k3f9a2")
	if waited {
		t.Fatal("the action waited for the whole restart")
	}
}

// A restart whose check fails stops the session that came up while it holds
// the agent: an action sent then waits until the stop is done, and never
// reaches the session being stopped.
func TestFailedRestartStopsUnderTheAgentLock(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "k3f9a2", sessA)
	f.resume["k3f9a2"] = "other" // Claude comes up on another session: the check fails
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	kill := rsKill
	acted := make(chan struct{})
	rsKill = func(name string) error {
		go func() {
			d.agents.Lock("k3f9a2")()
			note("action")
			close(acted)
		}()
		time.Sleep(50 * time.Millisecond)
		note("stopped")
		return kill(name)
	}
	d.Restart("k3f9a2", false, false)
	if r := waitRestartDone(t, d, "k3f9a2"); r.Result != model.RestartFailed {
		t.Fatalf("result %+v", r)
	}
	select {
	case <-acted:
	case <-time.After(2 * time.Second):
		t.Fatal("the action never got the agent")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, " ") != "stopped action" {
		t.Fatalf("order %q", order)
	}
}
