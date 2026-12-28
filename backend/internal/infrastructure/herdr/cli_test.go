//go:build !windows

package herdr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeBin writes a fake herdr with body as its script, on a PATH of its
// own, with HOME in a temp folder: no real herdr is found.
func fakeBin(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "herdr")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	return p
}

func TestCLIClientReadsASnapshot(t *testing.T) {
	bin := fakeBin(t, `[ "$1 $2 $3 $4" = "--machine p1 api snapshot" ] || exit 9
echo '{"id":"cli:api:snapshot","result":{"type":"session_snapshot","snapshot":{"agents":[{"terminal_id":"t1","pane_id":"w1:p1","agent":"codex","agent_status":"working"}],"workspaces":[{"workspace_id":"w1","label":"api"}]}}}'
`)
	if Bin() != bin {
		t.Fatalf("Bin: %q, want %q", Bin(), bin)
	}
	snap, err := CLIClient{Bin: bin, Machine: "p1"}.Read()
	if err != nil || len(snap.Agents) != 1 || snap.Agents[0].PaneID != "w1:p1" || snap.Agents[0].Status != "working" ||
		len(snap.Workspaces) != 1 || snap.Workspaces[0].Label != "api" {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
}

// A failure gives stderr's first line (herdr's JSON error: its message);
// stdin is closed, so nothing waits on a prompt; a call past its limit is
// stopped.
func TestCLIClientFailures(t *testing.T) {
	bin := fakeBin(t, `case "$3" in
api) echo '{"error":{"code":"unavailable","message":"machine Build machine is not reachable"}}' >&2; exit 1 ;;
pane) if read -r line; then echo "stdin was open: $line" >&2; exit 1; fi; echo ok ;;
agent) sleep 5 ;;
esac
`)
	c := CLIClient{Bin: bin, Machine: "p1"}
	if _, err := c.Read(); err == nil || !strings.Contains(err.Error(), "machine Build machine is not reachable") {
		t.Fatalf("read error: %v", err)
	}
	if err := c.SendText("w1:p1", "hi"); err != nil {
		t.Fatalf("send with stdin closed: %v", err)
	}
	c.Timeout = 300 * time.Millisecond
	start := time.Now()
	if err := c.Focus("w1:p1"); err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("slow call: %v", err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("the slow call took %s", d)
	}
	if _, err := (CLIClient{Machine: "p1"}).Read(); err == nil {
		t.Fatal("no binary: no error")
	}
}

// Machines keeps the enabled machines; a missing label is the id.
func TestMachines(t *testing.T) {
	bin := fakeBin(t, `[ "$1 $2 $3" = "machine list --json" ] || exit 9
echo '[{"id":"p1","label":"Build machine","enabled":true},{"id":"p2","label":"Old","enabled":false},{"id":"p3","label":"","enabled":true}]'
`)
	ms, err := Machines(context.Background(), bin)
	if err != nil || len(ms) != 2 || ms[0] != (Machine{"p1", "Build machine", true}) || ms[1].Label != "p3" {
		t.Fatalf("machines: %+v %v", ms, err)
	}
}

// A handle on a herdr machine goes to the CLI, a socket to the socket.
func TestAdapterPicksTheClient(t *testing.T) {
	fakeBin(t, "exit 0\n")
	if c, ok := (Adapter{}).client("machine:p1").(CLIClient); !ok || c.Machine != "p1" || c.Bin == "" {
		t.Fatalf("machine handle: %#v", (Adapter{}).client("machine:p1"))
	}
	if c, ok := (Adapter{}).client("/run/herdr.sock").(Client); !ok || c.Socket != "/run/herdr.sock" {
		t.Fatalf("socket handle: %#v", (Adapter{}).client("/run/herdr.sock"))
	}
	if _, ok := MachineOf("machine:"); ok {
		t.Fatal("an empty machine id")
	}
}
