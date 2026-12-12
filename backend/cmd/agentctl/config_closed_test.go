package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// configIn points the paths at a data folder of the test's own and, with
// write, puts config.json there with body.
func configIn(t *testing.T, body string, write bool) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	if write {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "config.json")
}

func closed(c fileConfig) bool {
	off := func(b *bool) bool { return b != nil && !*b }
	return c.Broken != nil && c.DeviceAddr == "" && c.LocalAddr == "127.0.0.1:7340" && c.TmuxSocket == "" &&
		off(c.Codex) && off(c.Orca) && off(c.Herdr) && off(c.Cmux)
}

// A missing config.json is the first run: the defaults, network listener on.
func TestConfigMissingIsTheFirstRun(t *testing.T) {
	configIn(t, "", false)
	c := loadConfig()
	if c.Broken != nil || c.DeviceAddr != ":7341" || c.Codex != nil || c.Orca != nil || c.problem() != "" {
		t.Errorf("no config.json gave %+v", c)
	}
}

// A config.json that is there but doesn't parse starts the deck closed,
// whatever it half says, and stays on disk as it was.
func TestConfigBrokenStartsClosed(t *testing.T) {
	for name, body := range map[string]string{
		"cut short":  `{"deviceAddr": "", "orca": false`,
		"wrong type": `{"deviceAddr": 7341, "tmuxSocket": "mine", "localAddr": "127.0.0.1:7350"}`,
		"empty":      "",
		"not json":   "deviceAddr = off",
	} {
		t.Run(name, func(t *testing.T) {
			path := configIn(t, body, true)
			c := loadConfig()
			if !closed(c) {
				t.Errorf("got %+v, want closed", c)
			}
			if p := c.problem(); !strings.Contains(p, "config.json doesn't parse") || !strings.Contains(p, path) {
				t.Errorf("problem line: %q", p)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != body {
				t.Errorf("config.json is now %q (%v), want it kept as %q", b, err, body)
			}
		})
	}
}

// A good config.json is read as it is.
func TestConfigGoodIsRead(t *testing.T) {
	configIn(t, `{"deviceAddr": "", "orca": false, "tmuxSocket": "mine"}`, true)
	c := loadConfig()
	if c.Broken != nil || c.DeviceAddr != "" || c.TmuxSocket != "mine" || c.Orca == nil || *c.Orca || c.Codex != nil {
		t.Errorf("got %+v", c)
	}
}

// A closed deck builds no device listener: no certificate authority, no
// TLS config, no node (other machines). The address is checked first: with
// one, devices() would make a certificate authority, whose key goes to the
// Keychain, so the test stops before it.
func TestClosedDeckHasNoDeviceListener(t *testing.T) {
	configIn(t, "{", true)
	w := &wiring{cfg: loadConfig()}
	if w.cfg.DeviceAddr != "" {
		t.Fatalf("a closed deck has the device address %q", w.cfg.DeviceAddr)
	}
	if err := w.devices(); err != nil {
		t.Fatal(err)
	}
	if w.deviceTLS != nil {
		t.Error("a closed deck set up the device listener")
	}
}

// A test deck (its own data folder) with a broken config.json doesn't
// start: it can't tell which tmux server is its own, and the default is
// another deck's. AGENTSTERM_TMUX_SOCKET names one, and the default data
// folder's deck uses the default anyway.
func TestBrokenConfigTmuxServer(t *testing.T) {
	broken := closedConfig(errors.New("unexpected end of JSON input"))
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "")
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	if err := brokenConfigStop(broken); err == nil || !strings.Contains(err.Error(), "won't start on the default tmux server") {
		t.Errorf("a test deck: %v", err)
	}
	if err := brokenConfigStop(fileConfig{}); err != nil {
		t.Errorf("a good config.json: %v", err)
	}
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "agentsdeck-test")
	if err := brokenConfigStop(broken); err != nil {
		t.Errorf("with AGENTSTERM_TMUX_SOCKET: %v", err)
	}
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "")
	t.Setenv("AGENTSTERM_HOME", "")
	if err := brokenConfigStop(broken); err != nil {
		t.Errorf("the default data folder: %v", err)
	}
}

// agentctl status says what's wrong with config.json, and serve on a test
// deck refuses with the same line, before it opens anything.
//
// If the refusal were ever lost, serve must still not reach anything real:
// it serves a demo, under a time limit, with the test guard on (a tmux
// command on the default server or a Keychain call panics), and with a
// tmux first in PATH that fails.
func TestBrokenConfigStatusAndServe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to build agentctl")
	}
	bin := t.TempDir()
	if out, err := exec.Command(gobin, "build", "-o", filepath.Join(bin, "agentctl"), ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(`{"deviceAddr": ""`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho 'not the real tmux' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"AGENTSTERM_HOME=" + data, "HOME=" + home, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		testguard.Env + "=1"}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "AGENTSTERM_HOME", "HOME", "PATH", "AGENTSTERM_SOCK", "AGENTSTERM_TMUX_SOCKET", "TMUX", testguard.Env:
			continue
		}
		env = append(env, kv)
	}
	out, _ := run(t, env, "status")
	if !strings.Contains(out, "config.json doesn't parse") || !strings.Contains(out, "starts closed") {
		t.Errorf("status:\n%s", out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(bin, "agentctl"), "serve", "--demo", "--log", filepath.Join(data, "agentd.log"))
	c.Env = env
	b, err := c.CombinedOutput()
	out = string(b)
	if ctx.Err() != nil {
		t.Fatalf("serve ran on for 10 s instead of refusing:\n%s", out)
	}
	if err == nil || !strings.Contains(out, "won't start on the default tmux server") {
		t.Errorf("serve: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(data, "agentd.sock")); err == nil {
		t.Error("serve opened its socket")
	}
}
