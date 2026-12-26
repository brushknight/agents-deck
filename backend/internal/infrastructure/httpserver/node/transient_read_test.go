//go:build unix

package node

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A moment when no file can be opened (too many open files: anyone can
// cause one by opening connections to the machines' port) is not a broken
// file: machines.json and the seen file stay where they are, the workspace
// keeps its machines, nothing is saved over them, no call runs while which
// ran can't be read, and the calls that ran before don't run again.
func TestTransientReadErrorKeepsTheWorkspaceAndTheKeys(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Name: "attic", Path: filepath.Join(dir, "machines.json")}
	m.Dir = dir
	if err := m.put(Machine{Name: "studio", Address: "192.0.2.10:7341"}); err != nil {
		t.Fatal(err)
	}
	ran := 0
	m.Exec = func(devices.Device, machines.Call) (int, []byte) { ran++; return 204, nil }
	batch := func(calls ...machines.Call) int {
		raw, _ := json.Marshal(map[string]any{"calls": calls})
		w := httptest.NewRecorder()
		m.ServeOutbox(w, httptest.NewRequest("POST", "/node/v1/outbox", bytes.NewReader(raw)), studio)
		var out struct{ Answers []machines.Answer }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return len(out.Answers)
	}
	if n := batch(call("k1"), call("k2"), call("k3")); n != 3 || ran != 3 {
		t.Fatalf("before: %d answers, %d ran", n, ran)
	}
	m.saveRemote("studio", &remoteSet{Agents: map[string]model.Agent{"k3f9a2": {ID: "k3f9a2", Title: "shop api"}}})

	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &old); err != nil {
		t.Fatal(err)
	}
	lim := old
	lim.Cur = 64
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		t.Skip("can't lower the open file limit here:", err)
	}
	var hold []*os.File
	for {
		f, err := os.Open(os.DevNull)
		if err != nil {
			break
		}
		hold = append(hold, f)
	}
	during := len(m.List())
	_, seenErr := m.loadSeen("studio")
	putErr := m.put(Machine{Name: "garage"})
	answered := batch(call("k4"))
	m.imu.Lock()
	m.remote = nil
	m.remoteSetLocked("studio")
	m.imu.Unlock()
	for _, f := range hold {
		f.Close()
	}
	_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &old)

	if during != 1 || seenErr == nil || putErr == nil || answered != 0 {
		t.Errorf("during: %d machines, seen err %v, put err %v, %d answered", during, seenErr, putErr, answered)
	}
	aside, _ := filepath.Glob(filepath.Join(dir, "*.bad-*"))
	aside2, _ := filepath.Glob(filepath.Join(dir, "outbox-seen", "*.bad-*"))
	aside3, _ := filepath.Glob(filepath.Join(dir, "remote-agents", "*.bad-*"))
	if len(aside)+len(aside2)+len(aside3) != 0 {
		t.Errorf("set aside: %v %v %v", aside, aside2, aside3)
	}
	if l := m.List(); len(l) != 1 || l[0].Name != "studio" {
		t.Errorf("after: %+v", l)
	}
	if n := batch(call("k1"), call("k2"), call("k3"), call("k4")); n != 4 || ran != 4 {
		t.Errorf("after: %d answers, %d runs of 4 calls", n, ran)
	}
}
