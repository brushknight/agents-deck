//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A demo deck starts, logs where it serves, and on SIGTERM stops cleanly:
// every cleanup serve defers runs (the machine meter stops, then the pid
// file goes), and the log ends with the stop.
func TestServeDemoStartsAndStops(t *testing.T) {
	env := demoDeck(t)
	var data string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTSTERM_HOME="); ok {
			data = v
		}
	}
	pidFile := filepath.Join(data, "agentd.pid")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		t.Fatalf("pid file holds %q", b)
	}
	// The pid file is in this test's own data folder: the process is the
	// demo deck demoDeck started.
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if _, err := os.Stat(pidFile); os.IsNotExist(err) {
			break
		} else if i == 100 {
			t.Fatal("the pid file is still there 10s after SIGTERM: serve didn't return")
		}
		time.Sleep(100 * time.Millisecond)
	}
	logb, _ := os.ReadFile(filepath.Join(data, "agentd.log"))
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(logb)), "\n") {
		// Drop the date and time log.Printf puts first.
		if f := strings.SplitN(l, " ", 3); len(f) == 3 {
			lines = append(lines, f[2])
		}
	}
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
