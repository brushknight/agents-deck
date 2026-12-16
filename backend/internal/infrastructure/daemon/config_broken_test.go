//go:build !windows

package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// A config.json the service started on broken is never half read: with
// one wrong type in it, "restore": "auto" and "sessions": "auto" still read
// as their defaults, and agents lost with the tmux server stay lost: none
// is started again next to the originals.
func TestBrokenConfigRelaunchesNothing(t *testing.T) {
	if _, err := exec.LookPath(tmux.Bin); err != nil {
		t.Skip("no tmux")
	}
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	oldBroken := ConfigBroken
	t.Cleanup(func() { ConfigBroken = oldBroken })
	own := tmuxtest.Own(t, "c")
	body := `{"deviceAddr": 7341, "tmuxSocket": "mine", "restore": "auto", "sessions": "auto", "mouse": "native", "term": "tmux", "header": "off"}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if CurrentRestore() != RestoreAuto {
		t.Fatal("the test file doesn't say restore auto")
	}
	ConfigBroken = func() bool { return true }
	for name, got := range map[string][2]string{
		"restore":  {CurrentRestore(), RestoreAsk},
		"sessions": {CurrentSessions(), SessionsPick},
		"mouse":    {CurrentMouse(), MouseTmux},
		"term":     {CurrentTerm(), TermITerm},
		"header":   {CurrentHeader(), HeaderOn},
	} {
		if got[0] != got[1] {
			t.Errorf("%s reads %q from a broken file, want the default %q", name, got[0], got[1])
		}
	}

	st := store.New(nil, "test", "0")
	d := &Daemon{Store: st, Agentctl: "/bin/true"}
	dir := t.TempDir()
	var ids []string
	for range 2 {
		id, err := d.Create(server.CreateOpts{Dir: dir, Tool: "shell"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go d.AutoRestores(ctx) // as serve runs it
	tmuxtest.EndServer(t, own)
	d.Adopt()
	time.Sleep(autoRestoreSettle + 500*time.Millisecond)
	if live := tmux.Sessions(); len(live) != 0 {
		t.Errorf("sessions started again: %v", live)
	}
	for _, id := range ids {
		if e, _ := st.Get(id); !e.A.Lost || e.A.Status != model.Exited {
			t.Errorf("%s: %+v, want lost", id, e.A)
		}
	}
}
