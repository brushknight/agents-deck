//go:build !windows

package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/orca"
)

// The terminal contract (terminal_contract_test.go) through the daemon, for
// the apps that run agents themselves. None of them is asked: they answer
// from their recordings (terminaltest), herdr and cmux on sockets the test
// serves, Orca's CLI played by this test binary (TestMain). Orca's runtime
// file, herdr's sockets and cmux's state files all point into the test's
// own folders.

func TestTerminalContractHerdr(t *testing.T) {
	r := terminaltest.Load(t, "herdr")
	fake, sock := terminaltest.Serve(t, r, `{"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`)
	t.Setenv("HERDR_SOCKET_PATH", sock)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	fastPrompts(t)

	d := &Daemon{Store: store.New(nil, "test", "0")}
	id := herdrAgentID(sock, "term_1")
	add := func() {
		d.Store.Add(&sessions.Entry{External: true, Session: sessions.Herdr(sock, r.Handle),
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "herdr", Status: model.Running}})
	}
	add()
	app, hd, _ := d.appOf(mustGet(t, d, id))
	c := d.herdrClient(sock)
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return typePrompt(app, hd, text) },
		keys:      func(key string) error { return app.Send(hd, key) },
		interrupt: func() error { return d.interrupt(id) },
		// Daemon.focusInApp then raises the terminal herdr runs in, on the
		// Mac: the contract stops at herdr.
		focus:   func() error { return c.Focus(r.Handle) },
		kill:    func() error { return d.Dismiss(id) },
		capture: func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			snap, err := c.Read()
			var panes []string
			for _, a := range snap.Agents {
				panes = append(panes, a.PaneID)
			}
			return panes, err
		},
		sent:   fake.Sent,
		want:   r.Want(),
		screen: r.Screen,
		gone: func(t *testing.T) {
			add()
			fake.Gone(t)
		},
	})
}

func TestTerminalContractCmux(t *testing.T) {
	r := terminaltest.Load(t, "cmux")
	// Once cmux lets the deck in, Client.Focus brings the cmux app forward
	// on the Mac: the recording must keep cmux refusing.
	for _, x := range r.Exchanges {
		if x.Ask == "focus" && !strings.Contains(strings.ToLower(string(x.Line())), "access denied") {
			t.Fatalf("cmux.json: the focus answer must be cmux's refusal, or the test opens cmux: %s", x.Line())
		}
	}
	fake, sock := terminaltest.Serve(t, r, `{"ok":false,"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`)
	t.Setenv("CMUX_SOCKET_PATH", sock)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home) // cmux's Claude hooks' file is read from here
	hooks := filepath.Join(cmux.StateDir(), "claude-hook-sessions.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o700); err != nil {
		t.Fatal(err)
	}
	// A session counts while its process lives: the test's own stands in.
	if err := os.WriteFile(hooks, []byte(r.HooksFile(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	fastPrompts(t)

	d := &Daemon{Store: store.New(nil, "test", "0")}
	d.cmux.dial = func() cmuxAPI { return cmux.Client{Socket: sock} }
	id := cmuxAgentID(r.Handle)
	add := func() {
		d.Store.Add(&sessions.Entry{External: true, Session: sessions.Cmux(r.Handle),
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "cmux", Status: model.Running}})
	}
	add()
	app, hd, _ := d.appOf(mustGet(t, d, id))
	c := d.cmuxClient()
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return typePrompt(app, hd, text) },
		keys:      func(key string) error { return app.Send(hd, key) },
		interrupt: func() error { return d.interrupt(id) },
		// The recording is cmux outside Automation mode, which refuses: once
		// it lets the deck in, Client.Focus also brings the cmux app forward
		// on the Mac, which a test must not do.
		focus:    func() error { return c.Focus(r.Handle) },
		focusErr: func(err error) bool { return errors.Is(err, cmux.ErrDenied) },
		kill:     func() error { return d.Dismiss(id) },
		capture:  func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			list, err := cmux.Sessions()
			var surfaces []string
			for _, s := range list {
				surfaces = append(surfaces, s.Surface)
			}
			return surfaces, err
		},
		sent:   fake.Sent,
		want:   r.Want(),
		screen: r.Screen,
		gone: func(t *testing.T) {
			add()
			fake.Gone(t)
			if err := os.Remove(hooks); err != nil { // cmux drops a session when it ends
				t.Fatal(err)
			}
		},
	})
}

// TestMain lets this test binary play Orca's CLI (terminaltest.StartOrcaCLI).
func TestMain(m *testing.M) {
	if code, ok := terminaltest.RunOrcaCLI(os.Args[1:]); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestTerminalContractOrca(t *testing.T) {
	r := terminaltest.Load(t, "orca")
	cli, self := terminaltest.StartOrcaCLI(t) // the client takes this CLI, never a running Orca's socket
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	fastPrompts(t)

	d := &Daemon{Store: store.New(nil, "test", "0")}
	c := orca.Client{Bin: self}
	d.orca.client = c
	const pane = "tab-1:leaf-1"
	id := orcaAgentID(pane)
	add := func() {
		d.Store.Add(&sessions.Entry{External: true, Session: sessions.Orca(r.Handle, pane),
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "orca", Status: model.Running}})
	}
	add()
	app, hd, _ := d.appOf(mustGet(t, d, id))
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return typePrompt(app, hd, text) },
		keys:      func(key string) error { return app.Send(hd, key) },
		interrupt: func() error { return d.interrupt(id) },
		// Daemon.focusInApp then brings the Orca app forward on the Mac: the
		// contract stops at Orca's CLI.
		focus:   func() error { return c.Switch(r.Handle) },
		kill:    func() error { return d.Dismiss(id) },
		capture: func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			snap, err := c.Read()
			var handles []string
			for _, tm := range snap.Terminals {
				handles = append(handles, tm.Handle)
			}
			return handles, err
		},
		sent:   cli.Sent,
		want:   r.Want(),
		screen: r.Screen,
		gone: func(t *testing.T) {
			add()
			cli.Gone(t)
		},
	})
}

func mustGet(t *testing.T, d *Daemon, id string) sessions.Entry {
	t.Helper()
	e, ok := d.Store.Get(id)
	if !ok {
		t.Fatalf("agent %s not on the deck", id)
	}
	return e
}
