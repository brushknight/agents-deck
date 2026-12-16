package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
)

// The terminal contract: what the deck asks of the place an agent runs, and
// what has to reach that place for each ask. The deck runs agents in its own
// tmux server, and mirrors the agents that Orca, herdr and cmux run. The
// same seven asks hold for all four:
//
//	type       a prompt: the text (one bracketed paste when it has newlines), then Enter
//	keys       an answer's key, typed as it is, without Enter
//	interrupt  Esc, which stops the agent's turn
//	focus      show the agent's terminal on the Mac
//	kill       dismiss: tmux stops the agent; an app keeps running it, the deck only lets go
//	capture    the agent's screen as text
//	list       the agents running there, by handle
//
// Once an agent is gone, type, keys and interrupt fail with an error (never
// a hang, a panic or a silent success), and list no longer has it.
//
// Each terminal is driven through the daemon (typePrompt, appOf,
// Daemon.interrupt, Daemon.Focus, Daemon.Dismiss), over the terminal port.
// terminaltest checks the same asks on each adapter of the port by itself.
//
// tmux runs for real, on a tmux server of the test's own (tmux -L), killed
// when the test ends. Orca, herdr and cmux are never asked: their answers are
// recorded beside the port (terminaltest, terminal_apps_contract_test.go).

// contractTerm is one terminal under the contract.
type contractTerm struct {
	handle string // the agent's handle in list

	typ       func(text string) error
	keys      func(key string) error
	interrupt func() error
	focus     func() error
	kill      func() error
	capture   func() (string, error)
	list      func() ([]string, error)

	// sent is what reached the terminal since the last call, waiting up to a
	// few seconds for want to arrive.
	sent func(t *testing.T, want string) string
	// want is what must reach the terminal for each ask.
	want map[string]string
	// screen is the whole screen capture must return, exactly.
	screen string
	// focusErr: focus fails like this here, by design (nil: it works).
	focusErr func(error) bool
	// kills: kill stops the agent (tmux), rather than only letting go (apps).
	kills bool
	// gone makes the agent go away: the deck still has it, the terminal doesn't.
	gone func(t *testing.T)
	// after, when set, runs after each ask (tmux: nothing reached the
	// other session on the same server).
	after func(t *testing.T, ask string)
}

const (
	contractPrompt = "fix the tests\nthen commit"
	contractLine   = "fix the tests" // a one-line prompt
	contractKey    = "2"
)

// runTerminalContract checks one terminal against the contract.
func runTerminalContract(t *testing.T, c contractTerm) {
	t.Helper()
	check := func(ask string) {
		t.Helper()
		if got := c.sent(t, c.want[ask]); got != c.want[ask] {
			t.Errorf("%s sent:\n%q\nwant\n%q", ask, got, c.want[ask])
		}
		if c.after != nil {
			c.after(t, ask)
		}
	}
	listed := func() bool {
		t.Helper()
		hs, err := c.list()
		if err != nil {
			t.Logf("list: %v", err)
		}
		return slices.Contains(hs, c.handle)
	}

	if !listed() {
		t.Fatalf("list: %q not running", c.handle)
	}
	check("list")

	screen, err := c.capture()
	if err != nil || screen != c.screen {
		t.Errorf("capture: %v\n%q\nwant\n%q", err, screen, c.screen)
	}
	check("capture")

	if err := c.typ(contractPrompt); err != nil {
		t.Errorf("type: %v", err)
	}
	check("type")

	if err := c.typ(contractLine); err != nil {
		t.Errorf("type, one line: %v", err)
	}
	check("type-line")

	if err := c.keys(contractKey); err != nil {
		t.Errorf("keys: %v", err)
	}
	check("keys")

	if err := c.interrupt(); err != nil {
		t.Errorf("interrupt: %v", err)
	}
	check("interrupt")

	err = c.focus()
	switch {
	case c.focusErr == nil && err != nil:
		t.Errorf("focus: %v", err)
	case c.focusErr != nil && !c.focusErr(err):
		t.Errorf("focus: %v, not the expected refusal", err)
	}
	check("focus")

	if err := c.kill(); err != nil {
		t.Errorf("kill: %v", err)
	}
	check("dismiss")
	if c.kills && listed() {
		t.Errorf("kill: %q still running", c.handle)
	}
	if !c.kills && !listed() {
		t.Errorf("kill: %q stopped; the deck must only let go of it", c.handle)
	}

	c.gone(t)
	for ask, f := range map[string]func() error{
		"type":      func() error { return c.typ(contractPrompt) },
		"keys":      func() error { return c.keys(contractKey) },
		"interrupt": c.interrupt,
	} {
		if err := within(t, ask, f); err == nil {
			t.Errorf("%s on a gone agent: no error", ask)
		}
	}
	if screen, err := c.capture(); err == nil && screen != "" {
		t.Errorf("capture on a gone agent: %q", screen)
	}
	if listed() {
		t.Errorf("list: a gone agent %q is still listed", c.handle)
	}
}

// within runs f with a time limit: a gone agent fails fast, it never hangs.
// After the limit it still waits for f (each tmux call has a limit of its
// own), so f never runs on after the test has put tmux.Socket back.
func within(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Errorf("%s: no answer after 10 s", what)
		<-done
		t.FailNow()
		return nil
	}
}

// TestTerminalContractTmux runs the contract against a real tmux server, on
// a socket of the test's own. The "agent" is a shell that asks for
// bracketed paste, like Claude Code, and writes every byte it gets to a
// file, so the test sees exactly what reached it. A second shell on the
// same server stands by: nothing meant for the agent may reach it.
func TestTerminalContractTmux(t *testing.T) {
	if _, err := exec.LookPath(tmux.Bin); err != nil {
		t.Skip("no tmux: the tmux contract runs on macOS CI and wherever tmux is installed")
	}
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	ownTmux(t)

	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true"}
	dir := t.TempDir()
	id := store.NewID()
	e := &sessions.Entry{Session: sessions.Tmux("a-" + id), A: model.Agent{ID: id, Tool: "claude", Status: model.Running, Cwd: dir}}
	d.Store.Add(e)
	// Lines the capture must give back as they are: indented ones (the first
	// too, so nothing may trim the screen), and one wider than the pane (200
	// columns), which tmux wraps and -J joins.
	wide := strings.Repeat("wide-", 50) + "end"
	keys := startShell(t, e.TmuxName, dir, "  deck contract ready", "    indented by four", wide)
	// Started last, so it is the session tmux picks when a call names none.
	other := "b-" + id
	otherKeys := startShell(t, other, dir, "bystander screen")

	read := 0
	runTerminalContract(t, contractTerm{
		handle:    e.TmuxName,
		typ:       func(text string) error { return typePrompt(d.tmuxTerm(), tmuxHandle(*e), text) },
		keys:      func(key string) error { return tmux.SendKeys(e.TmuxName, key) },
		interrupt: func() error { return d.interrupt(id) },
		focus:     func() error { return d.Focus(id) },
		kill:      func() error { return d.Dismiss(id) },
		capture:   func() (string, error) { return tmux.Capture(e.TmuxName, 0), nil },
		list: func() ([]string, error) {
			st := tmux.Look()
			if !st.Running {
				return nil, errors.New("the tmux server isn't running")
			}
			var names []string
			for name := range st.Activity {
				names = append(names, name)
			}
			return names, nil
		},
		sent: func(t *testing.T, want string) string {
			var got []byte
			deadline := time.Now().Add(5 * time.Second)
			for {
				got, _ = os.ReadFile(keys)
				if len(got)-read >= len(want) || time.Now().After(deadline) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if want == "" {
				time.Sleep(100 * time.Millisecond) // nothing must come: give it a moment to show up
				got, _ = os.ReadFile(keys)
			}
			s := string(got[min(read, len(got)):])
			read = len(got)
			return s
		},
		want: map[string]string{
			"type":      "\x1b[200~" + contractPrompt + "\x1b[201~\r",
			"type-line": "\x1b[200~" + contractLine + "\x1b[201~\r", // tmux brackets every paste the agent asked for
			"keys":      contractKey,
			"interrupt": "\x1b",
		},
		screen: "  deck contract ready\n    indented by four\n" + wide,
		// No terminal shows the test's own tmux server, so there is nothing
		// to bring forward: focus says how to open one instead. (With a
		// terminal attached, focus would raise a window on the Mac.)
		focusErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "agentctl attach "+id) },
		kills:    true,
		after: func(t *testing.T, ask string) {
			t.Helper()
			if b, _ := os.ReadFile(otherKeys); len(b) > 0 {
				t.Errorf("%s reached the other session: %q", ask, b)
			}
			if !tmux.Sessions()[other] {
				t.Errorf("%s: the other session is gone", ask)
			}
		},
		gone: func(t *testing.T) {
			// Dismiss took it off the deck; put it back as the deck had it.
			d.Store.Add(&sessions.Entry{Session: sessions.Tmux(e.TmuxName), A: model.Agent{ID: id, Tool: "claude", Status: model.Running, Cwd: dir}})
		},
	})
	if b, _ := os.ReadFile(otherKeys); len(b) > 0 {
		t.Errorf("a gone agent's asks reached the other session: %q", b)
	}
}

// startShell starts a session on the test's server whose shell prints
// lines, asks for bracketed paste and writes every byte it gets to the file
// it returns. It ends itself after two minutes, so a test killed before its
// cleanup (a timeout, Ctrl-C) can't leave the server running for good.
func startShell(t *testing.T, name, dir string, lines ...string) string {
	t.Helper()
	keys := filepath.Join(t.TempDir(), "keys")
	script := `(sleep 120; kill $$) & printf '%s\n'`
	for _, l := range lines {
		script += ` '` + l + `'`
	}
	script += `; printf '\033[?2004h'; stty raw -echo; exec dd bs=1 of='` + keys + `' 2>/dev/null`
	if err := tmux.NewSession(name, dir, nil, []string{"/bin/sh", "-c", script}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, name+" to start", func() bool {
		_, err := os.Stat(keys)
		return err == nil && strings.Contains(tmux.Capture(name, 0), strings.TrimSpace(lines[0]))
	})
	return keys
}

// ownTmux points the tmux package at a tmux server of the test's own, in a
// folder of the test's own (TMUX_TMPDIR), and when the test ends kills that
// server (and only it) and removes the folder with its socket file.
func ownTmux(t *testing.T) {
	t.Helper()
	// /tmp, not $TMPDIR: on macOS that is too long for a socket path.
	tmp, err := os.MkdirTemp("/tmp", "i00")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", tmp)
	sock := fmt.Sprintf(tmuxtest.Prefix+"i00-%d-%d", os.Getpid(), time.Now().UnixNano()%1e9)
	old := tmux.Socket
	tmux.Socket = sock
	t.Cleanup(func() {
		tmuxtest.EndServer(t, sock) // TMUX_TMPDIR is still set: this cleanup runs before Setenv's
		tmux.Socket = old
		os.RemoveAll(tmp)
	})
}

// waitUntil polls ok for up to 5 s.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("waited 5 s for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
