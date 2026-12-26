//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Deck is one agentctl serve process with everything of its own: data
// folder (AGENTSTERM_HOME), home folder, tmux server, dashboard and device
// ports, CA.
type Deck struct {
	t      *testing.T
	Name   string // its machine name
	Dir    string // its data folder
	Home   string // its home folder (HOME): ~ in its project folders
	Work   string // a folder to start agents in
	Local  string // the dashboard's address, 127.0.0.1:<port>
	Device string // the device listener's address, 127.0.0.1:<port>
	tmuxD  string // TMUX_TMPDIR
	socket string // the tmux server's name (tmux -L)
	// Bin is the agentctl this deck runs (run.bin when empty): an upgrade
	// scenario starts it on an earlier build first.
	Bin string

	cmd     *exec.Cmd
	exited  chan struct{}
	retries int // starts again after a port was taken
}

var decks atomic.Int64

// Config is what a deck's config.json starts with; NewDeck fills in the
// ports, the tmux server and the machine name, and turns off what a test
// deck has no use for.
type Config map[string]any

// NewDeck makes a deck called name (not started). A data folder made
// beforehand (an old one, to migrate) can be given in dir; else it gets a
// new one. Its processes and folders go at the end of the test.
func NewDeck(t *testing.T, name string, cfg Config) *Deck {
	t.Helper()
	n := decks.Add(1)
	base := filepath.Join(run.root, fmt.Sprintf("d%d", n))
	d := &Deck{t: t, Name: name, Dir: filepath.Join(base, "data"), Home: filepath.Join(base, "home"),
		tmuxD: filepath.Join(base, "tmux"), socket: fmt.Sprintf("e2e-%d", n)}
	d.Work = filepath.Join(d.Home, "work")
	for _, dir := range []string{d.Dir, d.Home, d.tmuxD, d.Work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d.Local, d.Device = freeAddr(t), freeAddr(t)
	c := Config{}
	if raw, err := os.ReadFile(filepath.Join(d.Dir, "config.json")); err == nil {
		_ = json.Unmarshal(raw, &c)
	}
	for k, v := range cfg {
		c[k] = v
	}
	c["machineName"] = name
	c["localAddr"] = d.Local
	if v, ok := c["deviceAddr"]; ok && v == "" {
		d.Device = "" // no device listener: a deck on its own (an older build would need the Keychain)
	} else {
		c["deviceAddr"] = d.Device
	}
	c["tmuxSocket"] = d.socket
	c["updates"] = "off" // never asks the network for a newer build
	if _, ok := c["pets"]; !ok {
		c["pets"] = map[string]any{"on": false}
	}
	d.writeConfig(c)
	// The mark that lets this deck keep its keys in files (paths.TestDeckKeys).
	if err := os.WriteFile(filepath.Join(d.Dir, ".e2e-test-deck"), []byte(run.guard), 0o600); err != nil {
		t.Fatal(err)
	}
	// Its tmux server, for the cleanups that run when a test can't
	// (run.sh's trap, the timer before -timeout): "TMUX_TMPDIR socket".
	record(filepath.Join("tmux", d.socket), d.tmuxD+" "+d.socket)
	t.Cleanup(d.cleanup)
	return d
}

// newPorts gives the deck new ports in its config.json (the device port
// only when it has a device listener).
func (d *Deck) newPorts() {
	c := Config{}
	_ = json.Unmarshal([]byte(readFile(filepath.Join(d.Dir, "config.json"))), &c)
	d.Local = freeAddr(d.t)
	c["localAddr"] = d.Local
	if d.Device != "" {
		d.Device = freeAddr(d.t)
		c["deviceAddr"] = d.Device
	}
	_ = os.Rename(filepath.Join(d.Dir, "e2e-serve.log"), filepath.Join(d.Dir, fmt.Sprintf("e2e-serve.log.%d", d.retries)))
	d.writeConfig(c)
}

func (d *Deck) writeConfig(c Config) {
	raw, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(filepath.Join(d.Dir, "config.json"), raw, 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// freeAddr is a free port on 127.0.0.1, from 20000 to 31999: below the
// ports the system hands out for outgoing connections (from 32768 on
// Linux, 49152 on macOS), so nothing else takes it before the deck binds
// it. Start tries again with new ports if one was taken anyway.
func freeAddr(t *testing.T) string {
	for range 12000 {
		p := 20000 + int(nextPort.Add(1)%12000)
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			l.Close()
			return l.Addr().String()
		}
	}
	t.Fatal("no free port from 20000 to 31999")
	return ""
}

var nextPort atomic.Int64

func init() { nextPort.Store(int64(os.Getpid() * 7 % 12000)) }

// env is the environment of the deck's processes: nothing of the user's
// deck, tmux or home goes through.
func (d *Deck) env() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case k == "HOME", k == "PATH", k == "TMUX", k == "TMUX_PANE", k == "TMUX_TMPDIR", k == "SHELL",
			strings.HasPrefix(k, "AGENTSTERM_"), strings.HasPrefix(k, "AGENTS_DECK_"), strings.HasPrefix(k, "CLAUDE_"), k == "CODEX_HOME":
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"HOME="+d.Home,
		"PATH="+run.stubPath,
		"SHELL=/bin/sh",
		"TMUX_TMPDIR="+d.tmuxD,
		"AGENTSTERM_HOME="+d.Dir,
		"AGENTSTERM_TEST_GUARD="+run.guard,
		"AGENTSTERM_TMUX_BIN="+run.stub,
		"AGENTSTERM_TMUX_SOCKET="+d.socket,
		"AGENTSTERM_LOCAL_ADDR="+d.Local,
		"AGENTS_DECK_BLE_HELPER=none",
	)
}

// Start starts agentctl serve and waits until it answers on its socket.
func (d *Deck) Start() {
	d.t.Helper()
	if d.cmd != nil {
		d.t.Fatalf("%s runs already", d.Name)
	}
	logf, err := os.OpenFile(filepath.Join(d.Dir, "e2e-serve.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		d.t.Fatal(err)
	}
	cmd := exec.Command(d.bin(), "serve")
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = d.env(), d.Home, logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // its own process group: killed whole
	if err := cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	pid := cmd.Process.Pid
	record(filepath.Join("pids", fmt.Sprint(pid)), d.Name)
	d.cmd, d.exited = cmd, make(chan struct{})
	go func() {
		_ = cmd.Wait()
		logf.Close()
		unrecord(filepath.Join("pids", fmt.Sprint(pid)))
		close(d.exited)
	}()
	Eventually(d.t, 30*time.Second, d.Name+" answers on its socket", func() (bool, string) {
		select {
		case <-d.exited:
			d.cmd = nil
			if strings.Contains(d.Log(), "address already in use") && d.retries < 3 {
				// Another process took a port between freeAddr and the
				// bind: new ports, and again.
				d.retries++
				d.newPorts()
				d.Start()
				return true, ""
			}
			d.t.Fatalf("%s stopped while starting:\n%s", d.Name, d.Log())
		default:
		}
		code, _ := d.API("GET", "/v1/state", nil, nil)
		return code == http.StatusOK, fmt.Sprint(code)
	})
}

// Stop stops the deck as the service manager would (SIGTERM), then kills it
// if it hasn't stopped in 15 s.
func (d *Deck) Stop() { d.stop(syscall.SIGTERM, 15*time.Second) }

// Kill kills the deck at once (a crash, a machine that loses power).
func (d *Deck) Kill() { d.stop(syscall.SIGKILL, 5*time.Second) }

func (d *Deck) stop(sig syscall.Signal, wait time.Duration) {
	d.t.Helper()
	if d.cmd == nil {
		return
	}
	pid := d.cmd.Process.Pid
	_ = syscall.Kill(-pid, sig) // the deck and anything it started in its group
	select {
	case <-d.exited:
	case <-time.After(wait):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-d.exited
	}
	d.cmd = nil
}

func (d *Deck) bin() string {
	if d.Bin != "" {
		return d.Bin
	}
	return run.bin
}

// Pause stops the deck's process without ending it (SIGSTOP): a laptop
// with its lid closed. Its tmux server and agents go on. Resume wakes it.
func (d *Deck) Pause()  { d.signal(syscall.SIGSTOP) }
func (d *Deck) Resume() { d.signal(syscall.SIGCONT) }

func (d *Deck) signal(sig syscall.Signal) {
	d.t.Helper()
	if d.cmd == nil {
		d.t.Fatalf("%s isn't running", d.Name)
	}
	if err := d.cmd.Process.Signal(sig); err != nil {
		d.t.Fatal(err)
	}
}

// Running says whether the deck's process runs.
func (d *Deck) Running() bool { return d.cmd != nil }

// cleanup stops the deck and its tmux server (both started here).
func (d *Deck) cleanup() {
	if d.cmd != nil {
		_ = d.cmd.Process.Signal(syscall.SIGCONT) // a paused deck can't stop
	}
	d.Kill()
	killTmux(d.tmuxD, d.socket)
	unrecord(filepath.Join("tmux", d.socket))
	if d.t.Failed() {
		d.t.Logf("%s's log:\n%s", d.Name, d.Log())
	}
}

// Log is the deck's log so far (its last 8 KiB).
func (d *Deck) Log() string {
	b, _ := os.ReadFile(filepath.Join(d.Dir, "e2e-serve.log"))
	if len(b) > 8<<10 {
		b = b[len(b)-8<<10:]
	}
	return string(b)
}

// CLI runs agentctl with args against this deck, as a user would. It
// returns what it printed (stdout and stderr) and its error.
func (d *Deck) CLI(args ...string) (string, error) {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, d.bin(), args...)
	cmd.Env, cmd.Dir = d.env(), d.Home
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// MustCLI is CLI that fails the test on an error.
func (d *Deck) MustCLI(args ...string) string {
	d.t.Helper()
	out, err := d.CLI(args...)
	if err != nil {
		d.t.Fatalf("%s: agentctl %s: %v\n%s", d.Name, strings.Join(args, " "), err, out)
	}
	return out
}

// API calls the deck's API on its socket (no token there, as for the CLI):
// /v1, /admin/v1 and /local. body is sent as JSON; out, when given, gets the
// answer. It returns the status and the body.
func (d *Deck) API(method, path string, body, out any) (int, []byte) {
	d.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	c := &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", d.Socket())
		}}}
	req, _ := http.NewRequest(method, "http://deck"+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(b, out); err != nil {
			d.t.Fatalf("%s %s %s: %v\n%s", d.Name, method, path, err, b)
		}
	}
	return resp.StatusCode, b
}

// Socket is the deck's socket, as paths.Socket finds it: in the data
// folder, or in the temporary folder when that path is too long.
func (d *Deck) Socket() string {
	p := filepath.Join(d.Dir, "agentd.sock")
	if len(p) < 100 {
		return p
	}
	sum := sha256.Sum256([]byte(d.Dir))
	return filepath.Join(os.TempDir(), "agentsterm-"+hex.EncodeToString(sum[:4])+".sock")
}

// Eventually polls cond every 250 ms until it holds, or fails the test
// after timeout with what cond said last.
func Eventually(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	end := time.Now().Add(timeout)
	last := ""
	for {
		ok, why := cond()
		if ok {
			return
		}
		last = why
		if time.Now().After(end) {
			t.Fatalf("after %v, still not: %s (last: %s)", timeout, what, last)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
