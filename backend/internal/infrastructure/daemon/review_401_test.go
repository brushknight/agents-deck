//go:build !windows

package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
)

// Review proof for #401: a herdr machine whose snapshot hangs (SSH stuck)
// doesn't hold WatchHerdr up once ctx ends: the CLI call runs under the
// daemon's ctx, and the hung herdr is killed.
func TestReview401ShutdownWaitsOnHungMachine(t *testing.T) {
	herdrMachineEvery = 20 * time.Millisecond
	t.Cleanup(func() { herdrMachineEvery = 5 * time.Second })
	f := newFakeHerdrCLI(t)
	f.snapshot(t, "p1", remoteSnap("idle", 1))
	// Replace the fake with one whose snapshot hangs for 4 s, noting its pid
	// (exec keeps it: the pid is the sleep's).
	pidFile := filepath.Join(f.dir, "pid")
	script := "#!/bin/sh\nif [ \"$1\" = machine ]; then cat '" + f.dir + "/machines.json'; exit 0; fi\necho $$ > '" + pidFile + "'\nexec /bin/sleep 4\n"
	if err := os.WriteFile(filepath.Join(f.dir, "herdr"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{Store: store.New(nil, "test", "0"), Cfg: Config{HerdrMachines: on()}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.WatchHerdr(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	var pid int
	for pid == 0 && time.Now().Before(deadline) {
		b, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the hanging snapshot never started")
	}
	start := time.Now()
	cancel()
	<-done
	took := time.Since(start)
	t.Logf("WatchHerdr returned %s after ctx was cancelled", took)
	if took > time.Second {
		t.Errorf("WatchHerdr took %s to stop: the herdr CLI call ignores the daemon's ctx", took)
	}
	// The hung herdr this test started is gone (signal 0 only asks).
	gone := false
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			gone = true
			break
		}
	}
	if !gone {
		t.Errorf("the hung herdr (pid %d) is still running after the stop", pid)
	}
}
