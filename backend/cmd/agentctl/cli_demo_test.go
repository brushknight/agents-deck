//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// On a demo deck: while the service runs, agentctl set goes to it over the
// socket, which refuses it (a demo never changes config.json) and logs the
// refusal with the setting and not its value; once it stops, the CLI writes
// config.json itself, keeping what else the file holds.
func TestConfigEditOnADemoDeck(t *testing.T) {
	// The shell's tmux and deck variables, as in an agent's pane on the
	// live deck: the test deck takes none of them, and names its own tmux
	// server.
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "agentsterm")
	t.Setenv("TMUX_PANE", "%9999")
	t.Setenv("AGENTSTERM_ID", "made-up-agent")
	env, srv := startDemoDeck(t, "r3l34s", "--still")
	var data, bin string
	var sockets []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "AGENTSTERM_TMUX_SOCKET":
			sockets = append(sockets, v)
		case "TMUX_PANE", "AGENTSTERM_ID", "TMUX", "AGENTSTERM_SOCK":
			t.Errorf("the test deck has %s", kv)
		}
	}
	if len(sockets) != 1 || !strings.HasPrefix(sockets[0], "agentsdeck-test-") {
		t.Fatalf("the test deck's tmux server: %q", sockets)
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTSTERM_HOME="); ok {
			data = v
		}
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			bin, _, _ = strings.Cut(v, string(os.PathListSeparator))
		}
	}
	// The first tmux in the deck's PATH runs and fails.
	var exit *exec.ExitError
	if out, err := exec.Command(filepath.Join(bin, "tmux"), "-V").CombinedOutput(); !errors.As(err, &exit) {
		t.Fatalf("the test deck's tmux: %v %s", err, out)
	}
	set := func(value string) (string, error) {
		t.Helper()
		cmd := exec.Command(filepath.Join(bin, "agentctl"), "set", "term", value)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	audit := func() string {
		b, _ := os.ReadFile(filepath.Join(data, "audit.log"))
		return string(b)
	}
	edits := func() int { return strings.Count(audit(), `"action":"config set"`) }

	if out, err := set("tmux"); err == nil || !strings.Contains(out, "a demo deck doesn't change config.json") {
		t.Fatalf("by the service: %v %q", err, out)
	}
	if n := edits(); n != 1 {
		t.Fatalf("the service's audit log has %d config edits", n)
	}
	if a := audit(); !strings.Contains(a, `"status":400`) || !strings.Contains(a, `"detail":"term"`) || strings.Contains(a, "tmux") {
		t.Fatalf("the refusal's audit line: %s", a)
	}

	if err := srv.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("serve didn't stop")
	}

	if out, err := set("window"); err != nil || out != "term = window" {
		t.Fatalf("by the CLI: %v %q", err, out)
	}
	if n := edits(); n != 1 {
		t.Fatalf("an edit with the service stopped went to it: %d in the audit log", n)
	}
	cfg := configfile.At(filepath.Join(data, "config.json")).Read()
	if cfg["term"] != "window" || cfg["localAddr"] == nil {
		t.Fatalf("config.json after the CLI's edit: %v", cfg)
	}
}
