package daemon

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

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
	d := &Daemon{Store: store.New("", "test", "0")}
	k := &keyLog{got: map[string][]string{}}
	d.herdr.dial = func(string) herdrAPI { return k }
	d.Store.Add(&store.Entry{HerdrPane: "w1:p2", A: model.Agent{ID: "h1", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})
	d.Store.Add(&store.Entry{HerdrPane: "w1:p3", A: model.Agent{ID: "h2", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})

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
	d := &Daemon{Store: store.New("", "test", "0")}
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
