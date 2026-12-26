package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	hatsrule "github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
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
	if msg, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err != nil || msg != "term = tmux" {
		t.Fatalf("set: %q %v", msg, err)
	}
	if _, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "nope"}); err == nil {
		t.Error("a bad value was set")
	}

	book := &hats.Book{Path: paths.Config()}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := applyConfigEdit(local.ConfigEdit{Op: "link-add", Port: fmt.Sprintf("/dev/cu.made-up-%d", i)}); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := book.Set(fmt.Sprintf("/tmp/made-up/p%d", i), hatsrule.Shapes[0], hatsrule.Colors[0], false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if msg, err := applyConfigEdit(local.ConfigEdit{Op: "link-rm", Port: "/dev/cu.made-up-0"}); err != nil || !strings.Contains(msg, "removed") {
		t.Fatalf("rm: %q %v", msg, err)
	}
	if _, err := applyConfigEdit(local.ConfigEdit{Op: "link-rm", Port: "/dev/cu.made-up-0"}); err == nil {
		t.Error("removed twice")
	}
	if _, err := applyConfigEdit(local.ConfigEdit{Op: "account-add", Name: "work", Dir: work, Color: "sky"}); err != nil {
		t.Fatal(err)
	}
	if _, err := applyConfigEdit(local.ConfigEdit{Op: "account-add", Name: "gone", Dir: filepath.Join(home, "none"), Color: "sky"}); err == nil {
		t.Error("an account without its folder")
	}
	if _, err := applyConfigEdit(local.ConfigEdit{Op: "account-default", Name: "nobody"}); err == nil {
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
	if _, err := applyConfigEdit(local.ConfigEdit{Op: "account-rm", Name: "work"}); err != nil || len(accounts.Configured()) != 0 {
		t.Errorf("rm account: %v", err)
	}
}

// A running service makes the edit. Only a service that has no such route
// (404, an older version) leaves it to the CLI; any other refusal is shown
// and the file is not touched.
func TestConfigEditGoesToTheService(t *testing.T) {
	home, err := os.MkdirTemp("", "ad") // short: a unix socket path is short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("AGENTSTERM_HOME", home)
	l, err := net.Listen("unix", paths.Socket())
	if err != nil {
		t.Skip("unix sockets:", err)
	}
	defer l.Close()
	var mu sync.Mutex
	code, body, calls := 200, `{"message": "term = tmux"}`, 0
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if r.URL.Path != "/local/config" {
			code = 599
		}
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	answer := func(c int, b string) { mu.Lock(); code, body = c, b; mu.Unlock() }

	if msg, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err != nil || msg != "term = tmux" {
		t.Fatalf("by the service: %q %v", msg, err)
	}
	answer(500, ``)
	if _, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err == nil {
		t.Fatal("a 500 was taken for an old service")
	}
	answer(400, `{"error": "term: no such value"}`)
	if _, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err == nil || err.Error() != "term: no such value" {
		t.Fatalf("a refusal: %v", err)
	}
	if _, err := os.Stat(paths.Config()); !os.IsNotExist(err) {
		t.Fatalf("the CLI wrote the file while the service runs: %v", err)
	}
	answer(404, `404 page not found`)
	os.MkdirAll(filepath.Dir(paths.Config()), 0o700)
	if msg, err := editConfig(local.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err != nil || msg != "term = tmux" {
		t.Fatalf("an older service: %q %v", msg, err)
	}
	if configfile.At(paths.Config()).Read()["term"] != "tmux" {
		t.Error("not written by the CLI for an older service")
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 4 {
		t.Errorf("%d calls", calls)
	}
}
