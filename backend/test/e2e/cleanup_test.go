//go:build e2e

package e2e

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// What the run started is written down under the run's folder, so it can
// be stopped even when the tests can't stop it themselves (a -timeout
// panic, a killed go test): pids/<pid> for each deck (its own process
// group) and tmux/<socket> ("TMUX_TMPDIR socket") for each tmux server.
// run.sh's trap and the timer below stop exactly those, nothing else.

func record(name, body string) {
	p := filepath.Join(run.root, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte(body), 0o600)
}

func unrecord(name string) { _ = os.Remove(filepath.Join(run.root, name)) }

// killTmux stops one of the run's tmux servers, through the stub.
func killTmux(tmuxDir, socket string) {
	kill := exec.Command(run.stub, "-L", socket, "kill-server")
	kill.Env = []string{"PATH=" + os.Getenv("PATH"), "TMUX_TMPDIR=" + tmuxDir}
	_ = kill.Run()
}

// cleanupAll kills every deck process group and tmux server still written
// down.
func cleanupAll() {
	pids, _ := os.ReadDir(filepath.Join(run.root, "pids"))
	for _, e := range pids {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 1 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		unrecord(filepath.Join("pids", e.Name()))
	}
	socks, _ := os.ReadDir(filepath.Join(run.root, "tmux"))
	for _, e := range socks {
		dir, sock, ok := strings.Cut(readFile(filepath.Join(run.root, "tmux", e.Name())), " ")
		if ok {
			killTmux(dir, sock)
		}
		unrecord(filepath.Join("tmux", e.Name()))
	}
}

// stopBeforeTimeout cleans up a minute before go test's -timeout would
// panic (and skip every cleanup), then lets the panic come.
func stopBeforeTimeout() {
	f := flag.Lookup("test.timeout")
	if f == nil {
		return
	}
	d, err := time.ParseDuration(f.Value.String())
	if err != nil || d <= 0 {
		return
	}
	margin := min(time.Minute, d/10)
	time.AfterFunc(d-margin, func() {
		fmt.Fprintln(os.Stderr, "e2e: -timeout is near: stopping every deck and tmux server of the run")
		cleanupAll()
	})
}
