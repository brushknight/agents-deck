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
)

// A demo deck started and stopped in this process leaves nothing running:
// every goroutine it started has ended once serve returns, an open event
// stream included, and the socket is gone. Run it with -race.
func TestServeStopsEverything(t *testing.T) {
	data, home := t.TempDir(), t.TempDir()
	t.Setenv("AGENTSTERM_HOME", data)
	t.Setenv("HOME", home)
	t.Setenv("AGENTSTERM_SOCK", "")
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cfg := fmt.Sprintf(`{"deviceAddr": "", "localAddr": %q}`, addr)
	if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// The runtime's signal loop, once started, stays for the process.
	warm := make(chan os.Signal, 1)
	signal.Notify(warm, syscall.SIGHUP)
	signal.Stop(warm)
	before := runtime.NumGoroutine()
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- runService([]string{"--demo", "--still", "--log", filepath.Join(data, "agentd.log")}, stop)
	}()
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(data, "agentd.sock"))
		}}}
	for i := 0; ; i++ {
		if resp, err := c.Get("http://agentd/v1/state"); err == nil {
			resp.Body.Close()
			break
		} else if i == 100 {
			b, _ := os.ReadFile(filepath.Join(data, "agentd.log"))
			t.Fatalf("the demo deck didn't come up: %v\n%s", err, b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// An event stream stays open across the stop.
	stream := &http.Client{Transport: c.Transport}
	resp, err := stream.Get("http://agentd/v1/events")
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

	stopped := time.Now()
	close(stop)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve didn't return 20s after the stop")
	}
	if d := time.Since(stopped); d > 4*time.Second {
		t.Errorf("the stop took %s: something waited for its time-out", d.Round(time.Millisecond))
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream is still open")
	}
	if _, err := os.Stat(filepath.Join(data, "agentd.sock")); !os.IsNotExist(err) {
		t.Errorf("the socket is still there: %v", err)
	}
	c.Transport.(*http.Transport).CloseIdleConnections()
	var now int
	for range 50 {
		if now = runtime.NumGoroutine(); now <= before {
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
	t.Fatalf("%d goroutines before, %d after the stop:\n%s", before, now, strings.Join(left, "\n\n"))
}
