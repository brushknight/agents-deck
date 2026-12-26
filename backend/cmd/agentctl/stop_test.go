//go:build !windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// inProcess is a demo deck served by runService in this test's process.
type inProcess struct {
	data   string
	addr   string // its web address
	c      *http.Client
	stop   chan struct{}
	done   chan error
	before int // goroutines before it started
}

// demoConfig writes a demo deck's config.json into a new data folder, with
// its web port on addr ("" picks a free one).
func demoConfig(t *testing.T, addr string) (data, webAddr string) {
	t.Helper()
	data, home := t.TempDir(), t.TempDir()
	t.Setenv("AGENTSTERM_HOME", data)
	t.Setenv("HOME", home)
	t.Setenv("AGENTSTERM_SOCK", "")
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	if addr == "" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr = l.Addr().String()
		l.Close()
	}
	cfg := fmt.Sprintf(`{"deviceAddr": "", "localAddr": %q}`, addr)
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	// The runtime's signal loop, once started, stays for the process.
	warm := make(chan os.Signal, 1)
	signal.Notify(warm, syscall.SIGHUP)
	signal.Stop(warm)
	return data, addr
}

func startInProcess(t *testing.T) *inProcess {
	t.Helper()
	p := &inProcess{stop: make(chan struct{}), done: make(chan error, 1)}
	p.data, p.addr = demoConfig(t, "")
	p.before = runtime.NumGoroutine()
	go func() {
		p.done <- runService([]string{"--demo", "--still", "--log", filepath.Join(p.data, "agentd.log")}, p.stop)
	}()
	p.c = &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", paths.Socket())
		}}}
	for i := 0; ; i++ {
		if resp, err := p.c.Get("http://agentd/v1/state"); err == nil {
			resp.Body.Close()
			break
		} else if i == 100 {
			b, _ := os.ReadFile(filepath.Join(p.data, "agentd.log"))
			t.Fatalf("the demo deck didn't come up: %v\n%s", err, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return p
}

// served waits for runService to return, and is its error.
func (p *inProcess) served(t *testing.T, within time.Duration) error {
	t.Helper()
	select {
	case err := <-p.done:
		return err
	case <-time.After(within):
		t.Fatalf("serve didn't return %s after the stop", within)
		return nil
	}
}

// allEnded fails the test unless every goroutine the deck started ended.
func (p *inProcess) allEnded(t *testing.T) {
	t.Helper()
	p.c.Transport.(*http.Transport).CloseIdleConnections()
	var now int
	for range 50 {
		if now = runtime.NumGoroutine(); now <= p.before {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	var left []string
	for _, g := range strings.Split(string(buf[:n]), "\n\n") {
		if !strings.Contains(g, "testing.") {
			left = append(left, g)
		}
	}
	t.Fatalf("%d goroutines before, %d after the stop:\n%s", p.before, now, strings.Join(left, "\n\n"))
}

// A demo deck started and stopped in this process leaves nothing running:
// every goroutine it started has ended once serve returns, an open event
// stream and an open Deck Link session included, and the socket is gone.
// Run it with -race.
func TestServeStopsEverything(t *testing.T) {
	p := startInProcess(t)
	// An event stream stays open across the stop.
	resp, err := p.c.Get("http://agentd/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
		}
		resp.Body.Close()
		close(ended)
	}()
	// So does a Deck Link session: a board on the socket.
	lconn, err := net.Dial("unix", paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer lconn.Close()
	fmt.Fprintf(lconn, "POST /local/link HTTP/1.1\r\nHost: agentd\r\nUpgrade: deck-link\r\nConnection: Upgrade\r\nContent-Length: 0\r\n\r\n")
	buf := make([]byte, 256)
	lconn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if n, _ := lconn.Read(buf); !strings.Contains(string(buf[:n]), "101") {
		t.Fatalf("no upgrade: %q", buf[:n])
	}
	linkEnded := make(chan struct{})
	go func() {
		b := make([]byte, 4096)
		lconn.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			if _, err := lconn.Read(b); err != nil {
				close(linkEnded)
				return
			}
		}
	}()

	stopped := time.Now()
	close(p.stop)
	if err := p.served(t, 20*time.Second); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if d := time.Since(stopped); d > 4*time.Second {
		t.Errorf("the stop took %s: something waited for its time-out", d.Round(time.Millisecond))
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream is still open")
	}
	select {
	case <-linkEnded:
	case <-time.After(3 * time.Second):
		t.Fatal("the Deck Link session is still open 3s after serve returned")
	}
	if _, err := os.Stat(paths.Socket()); !os.IsNotExist(err) {
		t.Errorf("the socket is still there: %v", err)
	}
	p.allEnded(t)
}

// SIGHUP (a closing terminal) stops the deck as SIGTERM does, and a second
// signal while the stop runs is swallowed: the stop goes on to the end
// instead of the process being killed (which would end this test binary).
func TestServeSIGHUPAndASecondSignal(t *testing.T) {
	old := stopping
	t.Cleanup(func() { stopping = old })
	stopping = func() {
		syscall.Kill(os.Getpid(), syscall.SIGTERM) // the second signal, during the stop
		time.Sleep(300 * time.Millisecond)
	}
	p := startInProcess(t)
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if err := p.served(t, 20*time.Second); err != nil {
		t.Fatalf("serve: %v", err)
	}
	logb, _ := os.ReadFile(filepath.Join(p.data, "agentd.log"))
	if !strings.Contains(string(logb), "stopping (SIGHUP)") {
		t.Fatalf("log:\n%s", logb)
	}
	if _, err := os.Stat(filepath.Join(p.data, "agentd.pid")); !os.IsNotExist(err) {
		t.Errorf("the pid file is still there: %v", err)
	}
	p.allEnded(t)
}

// A deck that fails once it started (here its web port is taken) stops what
// it started, as a stop does: nothing is left running, the socket is gone.
func TestServeStopsWhenAListenerFails(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	data, _ := demoConfig(t, busy.Addr().String())
	before := runtime.NumGoroutine()
	err = runService([]string{"--demo", "--still", "--log", filepath.Join(data, "agentd.log")}, make(chan struct{}))
	if err == nil {
		t.Fatal("served on a busy port")
	}
	if _, err := os.Stat(paths.Socket()); !os.IsNotExist(err) {
		t.Errorf("the socket is still there: %v", err)
	}
	p := &inProcess{c: &http.Client{Transport: &http.Transport{}}, before: before}
	p.allEnded(t)
}
