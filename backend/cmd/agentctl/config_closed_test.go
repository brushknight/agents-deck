package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/server"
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

// A config.json that is there but doesn't parse, can't be read or isn't a
// JSON object starts the deck closed, whatever it half says, and stays on
// disk as it was.
func TestConfigBrokenStartsClosed(t *testing.T) {
	for name, body := range map[string]string{
		"cut short":  `{"deviceAddr": "", "orca": false`,
		"wrong type": `{"deviceAddr": 7341, "tmuxSocket": "mine", "localAddr": "127.0.0.1:7350"}`,
		"empty":      "",
		"not json":   "deviceAddr = off",
		"null":       " null\n",
		"array":      `[{"deviceAddr": ""}]`,
		"string":     `"deviceAddr"`,
	} {
		t.Run(name, func(t *testing.T) {
			path := configIn(t, body, true)
			c := loadConfig()
			if !closed(c) {
				t.Errorf("got %+v, want closed", c)
			}
			if p := c.problem(); !strings.Contains(p, "config.json is broken") || !strings.Contains(p, path) {
				t.Errorf("problem line: %q", p)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != body {
				t.Errorf("config.json is now %q (%v), want it kept as %q", b, err, body)
			}
		})
	}
	if runtime.GOOS == "windows" {
		return // no file modes or links there
	}
	for name, setup := range map[string]func(path string) error{
		"unreadable": func(path string) error {
			if os.Getuid() == 0 {
				t.Skip("root reads any file")
			}
			if err := os.WriteFile(path, []byte(`{"deviceAddr": ":7341"}`), 0o600); err != nil {
				return err
			}
			t.Cleanup(func() { os.Chmod(path, 0o600) })
			return os.Chmod(path, 0)
		},
		"a folder":         func(path string) error { return os.Mkdir(path, 0o700) },
		"a link to itself": func(path string) error { return os.Symlink(path, path) },
		"a link to nothing": func(path string) error {
			return os.Symlink(filepath.Join(filepath.Dir(path), "gone.json"), path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := configIn(t, "", false)
			if err := setup(path); err != nil {
				t.Fatal(err)
			}
			if c := loadConfig(); !closed(c) {
				t.Errorf("got %+v, want closed", c)
			}
		})
	}
}

// Once this process started on a broken config.json, nothing reads half of
// it and nothing writes over it, until it restarts: not the settings the
// daemon reads, not hats, accounts or the Agents page, not an edit from
// Settings or agentctl set, and not loadConfig when the file is fixed
// meanwhile.
func TestBrokenConfigNothingHalfReadOrWritten(t *testing.T) {
	body := `{"deviceAddr": 7341, "restore": "auto", "sessions": "auto", "hats": {"/work": {"shape": "cap", "color": "teal"}}, ` +
		`"accounts": [{"name": "home", "dir": "/work/.claude", "color": "teal"}, {"name": "work", "dir": "/work/.claude-work", "color": "blue"}], "account": "work"}`
	path := configIn(t, body, true)
	old := daemon.ConfigBroken
	t.Cleanup(func() { daemon.ConfigBroken = old })
	if c := startConfig(); c.Broken == nil {
		t.Fatal("the test file isn't broken")
	}
	if daemon.CurrentRestore() != daemon.RestoreAsk || daemon.CurrentSessions() != daemon.SessionsPick {
		t.Errorf("restore %q, sessions %q: half read", daemon.CurrentRestore(), daemon.CurrentSessions())
	}
	if got := configfile.At(path).Read(); len(got) != 0 {
		t.Errorf("config.json reads as %v", got)
	}
	if over := (&hats.Book{Path: path}).Overrides(); len(over) != 0 {
		t.Errorf("hats: %v", over)
	}
	if accounts.InUse() {
		t.Error("accounts read from a broken file")
	}
	if _, err := applyConfigEdit(server.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err == nil {
		t.Error("an edit went through")
	}
	if b, _ := os.ReadFile(path); string(b) != body {
		t.Errorf("config.json is now %q", b)
	}
	if err := os.WriteFile(path, []byte(`{"deviceAddr": ":7341"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := loadConfig(); !closed(c) {
		t.Errorf("fixed while running: %+v, want closed until a restart", c)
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
// start: it can't tell which tmux server and dashboard port are its own,
// and the defaults are another deck's. AGENTSTERM_TMUX_SOCKET and
// AGENTSTERM_LOCAL_ADDR (on 127.0.0.1) name both; the default data
// folder's deck uses the defaults anyway.
func TestBrokenConfigTmuxServer(t *testing.T) {
	broken := closedConfig(errors.New("unexpected end of JSON input"))
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "")
	t.Setenv("AGENTSTERM_LOCAL_ADDR", "")
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	refused := func(what string) {
		t.Helper()
		if err := brokenConfigStop(broken); err == nil || !strings.Contains(err.Error(), "won't start on the default tmux server") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("a test deck")
	if err := brokenConfigStop(fileConfig{}); err != nil {
		t.Errorf("a good config.json: %v", err)
	}
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "agentsdeck-test")
	refused("a tmux server but the real dashboard port")
	for _, addr := range []string{"0.0.0.0:17461", "192.0.2.7:17461", ":17461", "127.0.0.1:0", "127.0.0.1",
		// a port of its own: a number from 1024 to 65535, not the real deck's
		"127.0.0.1:7340", "127.0.0.1:http", "127.0.0.1:99999", "127.0.0.1:-1", "127.0.0.1:00", "127.0.0.1:1023",
		"127.0.0.1:017461", "127.0.0.1:+17461"} {
		t.Setenv("AGENTSTERM_LOCAL_ADDR", addr)
		refused("dashboard " + addr)
	}
	t.Setenv("AGENTSTERM_LOCAL_ADDR", "127.0.0.1:17461")
	if err := brokenConfigStop(broken); err != nil {
		t.Errorf("with both named: %v", err)
	}
	if c := closedConfig(errors.New("x")); c.LocalAddr != "127.0.0.1:17461" {
		t.Errorf("a test deck's dashboard: %q", c.LocalAddr)
	}
	t.Setenv("AGENTSTERM_HOME", "")
	if c := closedConfig(errors.New("x")); c.LocalAddr != "127.0.0.1:7340" {
		t.Errorf("the default data folder takes AGENTSTERM_LOCAL_ADDR: %q", c.LocalAddr) // the real deck keeps its port
	}
	t.Setenv("AGENTSTERM_TMUX_SOCKET", "")
	t.Setenv("AGENTSTERM_LOCAL_ADDR", "")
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
	bin, data, env := brokenDeck(t)
	body, _ := os.ReadFile(filepath.Join(data, "config.json"))
	for _, cmd := range []string{"status", "doctor"} {
		out, _ := run(t, env, cmd)
		if !strings.Contains(out, "config.json is broken") || !strings.Contains(out, "starts closed") ||
			strings.Contains(out, "won't start on the default tmux server") { // it reports, it isn't refused
			t.Errorf("%s:\n%s", cmd, out)
		}
	}
	// Every command that would use the tmux server refuses, with the same
	// line, and leaves the file as it is. It is main's refusal: set's own
	// (editConfig) says something else.
	for _, args := range [][]string{{"set", "mouse", "native"}, {"attach", "k3f9a2"}, {"new", "-t", "x", data}, {"ls"}} {
		out, err := run(t, env, args...)
		if err == nil || !strings.Contains(out, "won't start on the default tmux server") {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
	if now, _ := os.ReadFile(filepath.Join(data, "config.json")); string(now) != string(body) {
		t.Errorf("config.json is now %q", now)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(bin, "agentctl"), "serve", "--demo", "--log", filepath.Join(data, "agentd.log"))
	c.Env = env
	b, err := c.CombinedOutput()
	out := string(b)
	if ctx.Err() != nil {
		t.Fatalf("serve ran on for 10 s instead of refusing:\n%s", out)
	}
	if err == nil || !strings.Contains(out, "won't start on the default tmux server") {
		t.Errorf("serve: %v\n%s", err, out)
	}
	t.Setenv("AGENTSTERM_HOME", data)
	if _, err := os.Stat(paths.Socket()); err == nil {
		t.Error("serve opened its socket")
	}
}

// A test deck with a broken config.json that names its own tmux server and
// dashboard port starts closed: it logs the line, hands it to the
// dashboard's API, and refuses to change settings.
func TestBrokenConfigClosedDeckRuns(t *testing.T) {
	bin, data, env := brokenDeck(t)
	body, _ := os.ReadFile(filepath.Join(data, "config.json"))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	env = append(env, "AGENTSTERM_TMUX_SOCKET=agentsdeck-test-closed", "AGENTSTERM_LOCAL_ADDR="+addr)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv := exec.CommandContext(ctx, filepath.Join(bin, "agentctl"), "serve", "--demo", "--still", "--log", filepath.Join(data, "agentd.log"))
	srv.Env = env
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = srv.Wait() })
	t.Setenv("AGENTSTERM_HOME", data)
	sock := paths.Socket() // the deck's, as it works it out (a short one for a long folder)
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}}
	var sys struct{ ConfigProblem string }
	for i := 0; ; i++ {
		res, err := client.Get("http://deck/admin/v1/system")
		if err == nil {
			err = json.NewDecoder(res.Body).Decode(&sys)
			res.Body.Close()
		}
		if err == nil {
			break
		}
		if i == 150 {
			log, _ := os.ReadFile(filepath.Join(data, "agentd.log"))
			t.Fatalf("the closed deck didn't come up: %v\n%s", err, log)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(sys.ConfigProblem, "config.json is broken") {
		t.Errorf("/admin/v1/system configProblem: %q", sys.ConfigProblem)
	}
	if log, _ := os.ReadFile(filepath.Join(data, "agentd.log")); !strings.Contains(string(log), "config.json is broken") {
		t.Errorf("the log doesn't say it:\n%s", log)
	}
	res, err := client.Post("http://deck/local/config", "application/json", strings.NewReader(`{"op": "set", "key": "term", "value": "tmux"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Error("the closed deck changed a setting")
	}
	if now, _ := os.ReadFile(filepath.Join(data, "config.json")); string(now) != string(body) {
		t.Errorf("config.json is now %q", now)
	}
}

// brokenDeck builds agentctl and gives a test deck's data folder with a
// config.json of one wrong type, and the environment to run agentctl in.
// If a refusal were ever lost, what runs must still not reach anything
// real: the test guard is on (a tmux command on the default server or a
// Keychain call panics), and a tmux first in PATH fails.
func brokenDeck(t *testing.T) (bin, data string, env []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to build agentctl")
	}
	bin = t.TempDir()
	if out, err := exec.Command(gobin, "build", "-o", filepath.Join(bin, "agentctl"), ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	data, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(`{"deviceAddr": 7341, "tmuxSocket": "mine", "restore": "auto"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\necho 'not the real tmux' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env = []string{"AGENTSTERM_HOME=" + data, "HOME=" + home, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		testguard.Env + "=1"}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "AGENTSTERM_HOME", "HOME", "PATH", "AGENTSTERM_SOCK", "AGENTSTERM_TMUX_SOCKET", "AGENTSTERM_LOCAL_ADDR", "TMUX", testguard.Env:
			continue
		}
		env = append(env, kv)
	}
	return bin, data, env
}

// The commands a test deck with a broken config.json still runs are these,
// and no more: each only reports, or never touches tmux.
func TestReportsOnlyIsShort(t *testing.T) {
	want := map[string]bool{"status": true, "doctor": true, "serve": true,
		"version": true, "--version": true, "help": true, "-h": true, "--help": true}
	if len(reportsOnly) != len(want) {
		t.Errorf("reportsOnly: %v", reportsOnly)
	}
	for cmd := range reportsOnly {
		if !want[cmd] {
			t.Errorf("%s runs on a broken test deck", cmd)
		}
	}
}
