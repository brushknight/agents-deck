package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// stubServer stands in for tmux under the daemon's own wiring: the rest of
// what d.lifecycle() is built with (the restore setting, the deck, the
// audit, the answer for watched sessions, the commands) is the daemon's.
type stubServer struct {
	mu      sync.Mutex
	alive   map[string]bool
	listErr error // the listing fails (tmux hangs or errors)
}

func (s *stubServer) Start(name, dir string, env, argv []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alive[name] = true
	return nil
}
func (s *stubServer) Has(name string) bool { s.mu.Lock(); defer s.mu.Unlock(); return s.alive[name] }
func (*stubServer) PanePID(string) int     { return 0 }
func (*stubServer) Send(string, string, ...string) error {
	return nil
}
func (s *stubServer) Kill(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.alive, name)
	return nil
}
func (*stubServer) Alive(int) bool { return false }
func (s *stubServer) List() (map[string]bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, false, s.listErr
	}
	out := map[string]bool{}
	for k, v := range s.alive {
		out[k] = v
	}
	return out, true, nil
}

// wiredDaemon is a daemon whose lifecycle is wired as serve wires it, with
// tmux swapped for a stand-in.
func wiredDaemon(t *testing.T, restore string) (*Daemon, *stubServer) {
	t.Helper()
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if restore != "" {
		os.MkdirAll(filepath.Dir(paths.Config()), 0o700)
		os.WriteFile(paths.Config(), []byte(`{"restore": "`+restore+`"}`), 0o600)
	}
	st := store.New(nil, "made-up", "0")
	m := deck.New(st)
	m.Remote = deck.RemoteFunc(func() []model.Agent { return []model.Agent{{ID: "far1@attic", Title: "garden", Status: model.Idle}} })
	d := &Daemon{Store: st, Deck: m}
	srv := &stubServer{alive: map[string]bool{}}
	d.lifecycle().Server = srv
	return d, srv
}

// The restore setting reaches the lifecycle: with "auto" an agent lost with
// the server comes back on its own, with "ask" it waits.
func TestLifecycleFollowsTheRestoreSetting(t *testing.T) {
	for _, mode := range []string{RestoreAsk, RestoreAuto} {
		d, srv := wiredDaemon(t, mode)
		d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-k3f9a2"), A: model.Agent{ID: "k3f9a2", Tool: "shell", Status: model.Exited, Cwd: t.TempDir()}})
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan struct{})
		go func() { d.AutoRestores(ctx); close(ended) }()
		d.lifecycle().MarkLost([]string{"k3f9a2"}, "made-up: server stopped")
		back := false
		for end := time.Now().Add(autoRestoreSettle + 2*time.Second); time.Now().Before(end) && !back; time.Sleep(50 * time.Millisecond) {
			e, _ := d.Store.Get("k3f9a2")
			back = !e.A.Lost && srv.Has("a-k3f9a2")
		}
		cancel()
		<-ended
		if back != (mode == RestoreAuto) {
			t.Errorf("restore %s: brought back %v", mode, back)
		}
	}
}

// A new agent's title is kept apart from the deck's, other machines' agents
// too.
func TestLifecycleTitlesSeeTheDeck(t *testing.T) {
	d, _ := wiredDaemon(t, "")
	id, err := d.Create(controller.CreateOpts{Dir: t.TempDir(), Tool: "shell", Title: "garden"})
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := d.Store.Get(id); e.A.Title != "garden-2" {
		t.Errorf("title %q, want garden-2", e.A.Title)
	}
}

// Each restart outcome reaches the daemon's audit, once.
func TestLifecycleAuditsRestarts(t *testing.T) {
	d, _ := wiredDaemon(t, "")
	var audited []string
	d.Audit = func(r model.RestartResult) { audited = append(audited, r.ID+" "+r.Result) }
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-busy01"), SessionID: sessA, A: model.Agent{ID: "busy01", Tool: "claude", Status: model.Running}})
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-nose01"), A: model.Agent{ID: "nose01", Tool: "claude", Status: model.Idle}})
	d.Restart("busy01", false, false)
	d.Restart("nose01", false, false)
	if got := strings.Join(audited, ", "); got != "busy01 skipped, nose01 failed" {
		t.Errorf("audited %q", got)
	}
}

// A Claude session started by hand can't be resumed from the deck: the
// answer says to use its own terminal.
func TestLifecycleAnswersForWatchedSessions(t *testing.T) {
	d, _ := wiredDaemon(t, "")
	d.Store.Add(&sessions.Entry{External: true, SessionID: sessA, A: model.Agent{ID: "w4tch1", Tool: "claude", Status: model.Exited, External: true}})
	if err := d.Resume("w4tch1"); !errors.Is(err, errLive) {
		t.Errorf("resume a watched session: %v", err)
	}
}

// Without Files, a daemon refuses to start rather than fail on its first
// read of history.json.
func TestNewNeedsFiles(t *testing.T) {
	old := Files
	Files = nil
	defer func() { Files = old }()
	if _, err := New(store.New(nil, "made-up", "0"), Config{}, "agentctl"); err == nil {
		t.Error("a daemon started without Files")
	}
}
