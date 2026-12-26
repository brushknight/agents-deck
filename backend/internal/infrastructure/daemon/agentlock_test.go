package daemon

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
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
	d.Store.Add(&sessions.Entry{Session: sessions.Herdr("", "w1:p2"), A: model.Agent{ID: "h1", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})
	d.Store.Add(&sessions.Entry{Session: sessions.Herdr("", "w1:p3"), A: model.Agent{ID: "h2", Tool: "claude", Status: model.Idle, External: true, App: "herdr"}})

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
	d.Store.Add(&sessions.Entry{Session: sessions.Herdr("", "w1:p2"), A: model.Agent{ID: "h1", Tool: "codex", Status: model.Running, External: true, App: "herdr"}})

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
				d.Store.Update("h1", func(e *sessions.Entry) bool {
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
