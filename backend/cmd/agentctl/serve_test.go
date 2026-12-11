//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A demo deck starts, logs where it serves, and on SIGTERM stops cleanly:
// every cleanup serve defers runs (the machine meter stops, then the pid
// file goes), and the log ends with the stop.
func TestServeDemoStartsAndStops(t *testing.T) {
	env, srv := startDemoDeck(t, "r3l34s", "--still")
	var data string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTSTERM_HOME="); ok {
			data = v
		}
	}
	pidFile := filepath.Join(data, "agentd.pid")
	if _, err := os.Stat(pidFile); err != nil {
		t.Fatalf("pid file: %v", err)
	}
	if err := srv.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve after SIGTERM: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve didn't return 10s after SIGTERM")
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("the pid file is still there after serve returned: %v", err)
	}
	logb, _ := os.ReadFile(filepath.Join(data, "agentd.log"))
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(logb)), "\n") {
		// Drop the date and time log.Printf puts first.
		if f := strings.SplitN(l, " ", 3); len(f) == 3 {
			lines = append(lines, f[2])
		}
	}
	// Every line a demo deck logs from start to stop. A PR that adds a
	// start-up or stop log line updates this list.
	want := []string{"agentctl dev serving web on http://", "stopping (SIGTERM)"}
	if len(lines) != len(want) {
		t.Fatalf("log:\n%s", logb)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w) {
			t.Fatalf("log line %d = %q, want %q...\n%s", i, lines[i], w, logb)
		}
	}
}
