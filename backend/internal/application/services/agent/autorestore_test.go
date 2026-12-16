package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// With restore "auto", agents lost with the tmux server are restored by
// AutoRestores, on the context serve gives it: nothing starts by itself, and
// a stop during the restore's first wait ends it at once.
func TestAutoRestoreRunsOnTheGivenContext(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(paths.Config()), 0o700)
	os.WriteFile(paths.Config(), []byte(`{"restore": "auto"}`), 0o600)
	d := &Daemon{Store: store.New(nil, "test", "0")}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-k3f9a2"), A: model.Agent{ID: "k3f9a2", Tool: "shell", Status: model.Exited}})
	d.markLost([]string{"k3f9a2"}, "made-up: tmux server stopped")
	d.markLost([]string{"k3f9a2"}, "made-up: again") // one is due already: doesn't block
	if len(d.restoreSignal()) != 1 {
		t.Fatal("no auto-restore due")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { d.AutoRestores(ctx); close(ended) }()
	time.Sleep(100 * time.Millisecond) // it took the request and waits for the store to settle
	cancel()
	select {
	case <-ended:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("AutoRestores didn't end with its context")
	}
	if e, _ := d.Store.Get("k3f9a2"); !e.A.Lost {
		t.Fatal("restored after the stop")
	}
}
