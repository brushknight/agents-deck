package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal/terminaltest"
)

// The terminal contract on a real tmux server of the test's own. The agent
// is a shell that asks for bracketed paste, like Claude Code, and writes
// every byte it gets to a file. A second shell on the same server, whose
// name starts with the agent's ("agent-1"), stands by: nothing meant for
// the agent may reach it, also once the agent is gone.
func TestTerminalContract(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil {
		t.Skip("no tmux: the tmux contract runs on macOS CI and wherever tmux is installed")
	}
	ownServer(t)
	// 100 lines of history, so 55 scroll off the 50-row pane and capture-back
	// must give exactly the last 40 of them, not 39 or 41; then lines the
	// capture must give back as they are: indented, and one wider than the
	// pane (200 columns), which tmux wraps and -J joins.
	var history []string
	for i := 1; i <= 100; i++ {
		history = append(history, fmt.Sprintf("  history %d", i))
	}
	wide := strings.Repeat("wide-", 50) + "end"
	screen := append(append([]string{}, history...), "  deck contract ready", "    indented by four", wide)
	keys := startShell(t, "agent", screen...)
	otherKeys := startShell(t, "agent-1", "the other session")

	read := 0
	terminaltest.Run(t, terminaltest.Case{
		Term:   Adapter{},
		Handle: terminal.Handle{ID: "agent"},
		Sent: func(t *testing.T, want string) string {
			var got []byte
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				got, _ = os.ReadFile(keys)
				if len(got)-read >= len(want) || time.Now().After(deadline) {
					break
				}
			}
			if want == "" {
				time.Sleep(100 * time.Millisecond) // nothing must come: give it a moment to show up
				got, _ = os.ReadFile(keys)
			}
			s := string(got[min(read, len(got)):])
			read = len(got)
			return s
		},
		Want: map[string]string{
			"type":       "\x1b[200~" + terminaltest.Prompt + "\x1b[201~\r",
			"type-line":  "\x1b[200~" + terminaltest.Line + "\x1b[201~\r", // tmux brackets every paste the agent asked for
			"keys":       terminaltest.Key,
			"keys-named": "\x1b[A\x1b[B\r",
			"interrupt":  "\x1b",
		},
		Screen: strings.Join(screen[55:], "\n"),
		Back:   strings.Join(screen[15:], "\n"),
		Kills:  true,
		Gone:   func(*testing.T) {}, // kill ended its session
		After: func(t *testing.T, ask string) {
			t.Helper()
			if b, _ := os.ReadFile(otherKeys); len(b) > 0 {
				t.Errorf("%s reached the other session: %q", ask, b)
			}
			if !Sessions()["agent-1"] {
				t.Errorf("%s: the other session is gone", ask)
			}
		},
	})
}

// ownServer points the package at a tmux server of the test's own, in a
// folder of the test's own (TMUX_TMPDIR), and when the test ends kills that
// server (and only it) and removes the folder with its socket file.
func ownServer(t *testing.T) {
	t.Helper()
	// /tmp, not $TMPDIR: on macOS that is too long for a socket path.
	tmp, err := os.MkdirTemp("/tmp", "term")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", tmp)
	sock := fmt.Sprintf("agentsdeck-term-%d-%d", os.Getpid(), time.Now().UnixNano()%1e9)
	old := Socket
	Socket = sock
	t.Cleanup(func() {
		kill := exec.Command(Bin, "-L", sock, "kill-server")
		kill.Env = append(os.Environ(), "TMUX_TMPDIR="+tmp)
		_ = kill.Run()
		Socket = old
		os.RemoveAll(tmp)
	})
}

// startShell starts a session whose shell prints lines, asks for bracketed
// paste and writes every byte it gets to the file it returns. It ends itself
// after two minutes, so a test killed before its cleanup can't leave the
// server running for good.
func startShell(t *testing.T, name string, lines ...string) string {
	t.Helper()
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	script := `(sleep 120; kill $$) & printf '%s\n'`
	for _, l := range lines {
		script += ` '` + l + `'`
	}
	script += `; printf '\033[?2004h'; stty raw -echo; exec dd bs=1 of='` + keys + `' 2>/dev/null`
	if err := NewSession(name, dir, nil, []string{"/bin/sh", "-c", script}); err != nil {
		t.Fatal(err)
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(keys); err == nil && strings.Contains(Capture(name, 0), last[:min(len(last), 20)]) {
			return keys
		}
		if time.Now().After(deadline) {
			t.Fatalf("waited 5 s for %s to start", name)
		}
	}
}

// A session that's gone is gone: its name doesn't reach another session
// whose name starts with it (tmux matches a bare name as a prefix). Every
// command that names a session is tried on "a" after it ended, with "a-1"
// running beside it.
func TestGoneSessionReachesNoOther(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil {
		t.Skip("no tmux")
	}
	ownServer(t)
	startShell(t, "a", "the agent")
	keys := startShell(t, "a-1", "the other session")
	if err := Kill("a"); err != nil {
		t.Fatal(err)
	}
	if err := SendKeys("a", "x", "Enter"); err == nil {
		t.Error("send-keys to a gone session: no error")
	}
	if err := Paste("a", "x"); err == nil {
		t.Error("paste to a gone session: no error")
	}
	if s := Capture("a", 0); s != "" {
		t.Errorf("capture of a gone session: %q", s)
	}
	if pid := PanePID("a"); pid != 0 {
		t.Errorf("the pane of a gone session: %d", pid)
	}
	if err := Kill("a"); err == nil {
		t.Error("kill of a gone session: no error")
	}
	time.Sleep(100 * time.Millisecond) // anything typed has time to arrive
	if b, _ := os.ReadFile(keys); len(b) > 0 {
		t.Errorf("a-1 got %q", b)
	}
	if !Sessions()["a-1"] {
		t.Error("a-1 is gone")
	}
}
