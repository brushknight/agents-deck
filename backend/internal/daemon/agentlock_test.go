package daemon

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/herdr"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// keyLog is an app's terminal that records, in order, what reaches it.
type keyLog struct {
	fakeHerdr
	mu  sync.Mutex
	got map[string][]string // by pane
}

func (k *keyLog) Read() (herdr.Snapshot, error) { return herdr.Snapshot{}, nil }
func (k *keyLog) SendText(pane, text string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.got[pane] = append(k.got[pane], "text "+text)
	return nil
}
func (k *keyLog) SendKeys(pane string, keys ...string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.got[pane] = append(k.got[pane], "keys "+strings.Join(keys, " "))
	return nil
}

// Two senders typing into one agent at once never interleave their keys:
// each prompt's Enter follows its own text. Run it with -race.
func TestTwoSendersOneAgent(t *testing.T) {
	fastPrompts(t)
	d := &Daemon{Store: store.New(nil, "test", "0")}
	k := &keyLog{got: map[string][]string{}}
	d.herdr.dial = func(string) herdrAPI { return k }
	d.Store.Add(&store.Entry{Session: store.Herdr("", "w1:p2"), A: model.Agent{ID: "h1", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})
	d.Store.Add(&store.Entry{Session: store.Herdr("", "w1:p3"), A: model.Agent{ID: "h2", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})

	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := []string{"h1", "h2"}[i%2]
			var err error
			if i%3 == 0 {
				err = d.Type(id, fmt.Sprintf("p%d", i))
			} else {
				err = d.Prompt(id, fmt.Sprintf("p%d", i), false)
			}
			if err != nil {
				t.Error(err)
			}
			_, _ = d.Store.Get(id) // a reader at the same time
		}()
	}
	wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	for pane, got := range k.got {
		if len(got) != 6 {
			t.Fatalf("%s got %q", pane, got)
		}
		for i := 0; i < len(got); i += 2 { // each text, then its Enter
			if !strings.HasPrefix(got[i], "text ") || got[i+1] != "keys enter" {
				t.Fatalf("%s: keys interleaved: %q", pane, got)
			}
		}
	}
}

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

// Answers and interrupts take the agent's lock too, on the bus, which shares
// the daemon's locks: neither lands between a prompt's text and its Enter.
// Run it with -race.
func TestAnswersAndInterruptsWaitTheirTurn(t *testing.T) {
	fastPrompts(t)
	d := &Daemon{Store: store.New(nil, "test", "0")}
	b := bus.New(d.Locks(), nil, nil)
	agentsvc.Register(b, agentsvc.NewService(d))
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	k := &keyLog{got: map[string][]string{}}
	d.herdr.dial = func(string) herdrAPI { return k }
	d.Store.Add(&store.Entry{Session: store.Herdr("", "w1:p2"), A: model.Agent{ID: "h1", Tool: "codex", Status: model.Running, External: true, App: "herdr"}})

	var wg sync.WaitGroup
	var mu sync.Mutex
	typed := 0
	for i := range 3 {
		wg.Add(3)
		go func() { // prompts typed ahead (the agent works)
			defer wg.Done()
			for j := range 4 {
				for range 50 { // refused while a question is open: again
					if d.Type("h1", fmt.Sprintf("p%d-%d", i, j)) == nil {
						mu.Lock()
						typed++
						mu.Unlock()
						break
					}
					time.Sleep(2 * time.Millisecond)
				}
			}
		}()
		go func() { // interrupts
			defer wg.Done()
			for range 4 {
				_, _ = bus.Send[agentinterrupt.AgentInterruptCommand, agentsvc.Done](context.Background(), b,
					agentinterrupt.AgentInterruptCommand{AgentID: "h1", Caller: by})
				time.Sleep(15 * time.Millisecond)
			}
		}()
		go func() { // answers to a question that comes up
			defer wg.Done()
			for j := range 4 {
				pid := fmt.Sprintf("q%d-%d", i, j)
				d.Store.Update("h1", func(e *store.Entry) bool {
					e.SetStatus(model.Waiting)
					e.A.Waiting = &model.Prompt{ID: pid, Kind: "question", Options: []model.Option{{Key: "1", Label: "yes"}}}
					return true
				})
				_, _ = bus.Send[agentanswer.AgentAnswerCommand, agentsvc.Done](context.Background(), b,
					agentanswer.AgentAnswerCommand{AgentID: "h1", PromptID: pid, Key: "1", Caller: by})
				time.Sleep(15 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	got := k.got["w1:p2"]
	if typed == 0 {
		t.Fatalf("no prompt went in: %q", got)
	}
	for i, g := range got {
		if strings.HasPrefix(g, "text ") && strings.Contains(g, "p") && (i+1 >= len(got) || got[i+1] != "keys enter") {
			t.Fatalf("something landed between a prompt and its Enter: %q", got)
		}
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
