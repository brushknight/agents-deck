package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/server"
)

// agentctl set, link add and rm and account add, default and rm, with the
// service stopped: the CLI writes through configfile, together with the
// service's own writers, and keeps keys it doesn't know.
func TestConfigEditsWithTheServiceStopped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", home)
	if err := os.MkdirAll(filepath.Dir(paths.Config()), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(paths.Config(), []byte(`{"someday": 7}`), 0o600)
	work := filepath.Join(home, "claude-work")
	os.Mkdir(work, 0o700)

	// No service: editConfig falls back to writing the file.
	if msg, err := editConfig(server.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err != nil || msg != "term = tmux" {
		t.Fatalf("set: %q %v", msg, err)
	}
	if _, err := editConfig(server.ConfigEdit{Op: "set", Key: "term", Value: "nope"}); err == nil {
		t.Error("a bad value was set")
	}

	book := &hats.Book{Path: paths.Config()}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := applyConfigEdit(server.ConfigEdit{Op: "link-add", Port: fmt.Sprintf("/dev/cu.made-up-%d", i)}); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := book.Set(fmt.Sprintf("/tmp/made-up/p%d", i), hats.Shapes[0], hats.Colors[0], false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if msg, err := applyConfigEdit(server.ConfigEdit{Op: "link-rm", Port: "/dev/cu.made-up-0"}); err != nil || !strings.Contains(msg, "removed") {
		t.Fatalf("rm: %q %v", msg, err)
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "link-rm", Port: "/dev/cu.made-up-0"}); err == nil {
		t.Error("removed twice")
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "account-add", Name: "work", Dir: work, Color: "sky"}); err != nil {
		t.Fatal(err)
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "account-add", Name: "gone", Dir: filepath.Join(home, "none"), Color: "sky"}); err == nil {
		t.Error("an account without its folder")
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "account-default", Name: "nobody"}); err == nil {
		t.Error("a default that isn't an account")
	}

	cfg := configfile.At(paths.Config()).Read()
	var l struct{ Ports []struct{ Path string } }
	configfile.Decode(cfg, "link", &l)
	if cfg["term"] != "tmux" || cfg["someday"] != float64(7) || len(l.Ports) != 5 || len(book.Overrides()) != 6 {
		t.Errorf("config %v", cfg)
	}
	if list := accounts.Configured(); len(list) != 1 || accounts.Default().Name != "work" {
		t.Errorf("accounts %+v", list)
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "account-rm", Name: "work"}); err != nil || len(accounts.Configured()) != 0 {
		t.Errorf("rm account: %v", err)
	}
}
