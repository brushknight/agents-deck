package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	petsrule "github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
)

// A background job that panics is logged with its stack and starts again;
// all of them end with the root context, and the stops run before the end.
func TestJobsRecoverAndStop(t *testing.T) {
	var logs syncBuf
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	old := restartAfterPanic
	restartAfterPanic = 10 * time.Millisecond
	t.Cleanup(func() { restartAfterPanic = old })

	w := &App{}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	var runs, quiet atomic.Int32
	w.run("flaky", func(ctx context.Context) {
		if runs.Add(1) < 3 {
			panic("made-up failure")
		}
		<-ctx.Done()
	})
	w.run("quiet", func(ctx context.Context) { quiet.Add(1); <-ctx.Done() })
	var order []string
	w.onStop(func() { order = append(order, "first") })
	w.onStop(func() { order = append(order, "second") })
	w.start()
	for i := 0; runs.Load() < 3; i++ {
		if i == 200 {
			t.Fatalf("flaky ran %d times", runs.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	w.shutdown()
	w.shutdown() // once
	if quiet.Load() != 1 || strings.Join(order, " ") != "second first" {
		t.Errorf("quiet ran %d times, stops %v", quiet.Load(), order)
	}
	if n := strings.Count(logs.String(), "flaky: panic: made-up failure (starting it again)"); n != 2 {
		t.Errorf("%d panics logged:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "goroutine") {
		t.Error("no stack logged")
	}
}

// stopRig is an app with a real store and pets book in a temp folder;
// the store saves only when the stop flushes it.
func stopRig(t *testing.T) (w *App, agentsFile, petsFile string) {
	t.Helper()
	dir := t.TempDir()
	agentsFile, petsFile = filepath.Join(dir, "agents.json"), filepath.Join(dir, "pets.json")
	w = &App{}
	w.begin()
	w.agents = &AgentsModule{Store: store.New(filestore.AgentFile{Path: agentsFile}, "made-up", "0")}
	w.agents.Store.Close() // no saver: only the stop's flush writes agents.json
	w.hats = &HatsModule{Pets: pets.Open(petsFile, func() pets.Config { return pets.Defaults() })}
	return w, agentsFile, petsFile
}

// The order of a stop: the root context ends; Telegram finishes its
// delivery while the jobs end; then the areas' stops; then the state is
// saved, with what Telegram and the jobs did last in it; the pets too.
func TestStopOrder(t *testing.T) {
	w, agentsFile, petsFile := stopRig(t)
	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	w.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "made-up one"}})
	w.hats.Pets.Feed([]petsrule.Sight{{ID: "a1", Session: "made-up-session", Status: model.Running}}) // a pet to save
	w.telegram = &TelegramModule{}
	w.telegram.Stop = func() {
		if w.ctx.Err() == nil {
			note("telegram before the context ended")
		}
		time.Sleep(100 * time.Millisecond) // a delivery under way
		w.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "a2", Title: "made-up from telegram"}})
		note("telegram")
	}
	w.run("queue", func(ctx context.Context) {
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond) // its last delivery
		w.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "a3", Title: "made-up from the queue"}})
		note("job")
	})
	w.onStop(func() {
		if _, err := os.Stat(agentsFile); err == nil {
			note("saved before the areas stopped")
		}
		note("area")
	})
	w.start()
	w.shutdown()
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, " ") != "telegram job area" {
		t.Errorf("order %q", order)
	}
	b, _ := os.ReadFile(agentsFile)
	for _, id := range []string{"a1", "a2", "a3"} {
		if !strings.Contains(string(b), `"`+id+`"`) {
			t.Errorf("%s is not in the saved state: %s", id, b)
		}
	}
	if _, err := os.Stat(petsFile); err != nil {
		t.Errorf("pets not saved: %v", err)
	}
}

// A job that ignores the stop and a Telegram stop that hangs: the stop
// still ends within stopWait (both waited for together, not one after the
// other), and the state is saved.
func TestStopIsBounded(t *testing.T) {
	w, agentsFile, _ := stopRig(t)
	old := stopWait
	stopWait = 300 * time.Millisecond
	t.Cleanup(func() { stopWait = old })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	w.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "made-up one"}})
	w.telegram = &TelegramModule{}
	w.telegram.Stop = func() { time.Sleep(250 * time.Millisecond) }
	w.run("stuck", func(context.Context) { <-release })
	w.start()
	t0 := time.Now()
	w.shutdown()
	if d := time.Since(t0); d > 450*time.Millisecond {
		t.Errorf("the stop took %v for a %v bound", d, stopWait)
	}
	if b, _ := os.ReadFile(agentsFile); !strings.Contains(string(b), `"a1"`) {
		t.Errorf("not saved: %s", b)
	}
}
