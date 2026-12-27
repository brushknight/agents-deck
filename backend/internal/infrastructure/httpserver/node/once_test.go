package node

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

var studio = devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Admin}

// receiver is a machine whose Exec counts the calls it runs and can look
// at its own files while one runs.
func receiver(t *testing.T) (*Manager, *[]string) {
	t.Helper()
	m := &Manager{Name: "attic"}
	m.Dir = t.TempDir()
	ran := &[]string{}
	m.Exec = func(_ devices.Device, c machines.Call) (int, []byte) {
		*ran = append(*ran, c.Key)
		return http.StatusNoContent, nil
	}
	return m, ran
}

func act(m *Manager, c machines.Call) *httptest.ResponseRecorder {
	b, _ := json.Marshal(c)
	w := httptest.NewRecorder()
	m.ServeAct(w, httptest.NewRequest("POST", "/node/v1/act", bytes.NewReader(b)), studio)
	return w
}

func outbox(m *Manager, calls ...machines.Call) (int, []machines.Answer) {
	b, _ := json.Marshal(map[string]any{"calls": calls})
	w := httptest.NewRecorder()
	m.ServeOutbox(w, httptest.NewRequest("POST", "/node/v1/outbox", bytes.NewReader(b)), studio)
	var out struct{ Answers []machines.Answer }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out.Answers
}

func call(key string) machines.Call {
	return machines.Call{Key: key, By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents/k3f9a2/interrupt"}
}

// Risk 12: a call's key is on disk, as started, before the call runs.
func TestKeyKeptBeforeTheCallRuns(t *testing.T) {
	m, ran := receiver(t)
	var onDisk machines.Answer
	m.Exec = func(_ devices.Device, c machines.Call) (int, []byte) {
		b, err := os.ReadFile(m.seenPath("studio"))
		if err != nil {
			t.Fatalf("nothing kept before the call ran: %v", err)
		}
		var seen map[string]machines.Answer
		_ = json.Unmarshal(b, &seen)
		onDisk = seen[c.Key]
		*ran = append(*ran, c.Key)
		return http.StatusNoContent, nil
	}
	if w := act(m, call("k1")); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"code":204`) {
		t.Fatalf("act: %d %s", w.Code, w.Body)
	}
	if onDisk.Key != "k1" || onDisk.Code != 0 {
		t.Fatalf("on disk while it ran: %+v", onDisk)
	}
	seen, _ := m.loadSeen("studio")
	if seen["k1"].Code != http.StatusNoContent || len(*ran) != 1 {
		t.Fatalf("after: %+v, ran %v", seen, *ran)
	}
}

// A call this machine was running when it stopped (its key kept as started,
// never answered) is not run again, live or from the outbox: its answer
// says it may have run, and stays that answer.
func TestCallStartedBeforeAStopIsNotRunAgain(t *testing.T) {
	m, ran := receiver(t)
	os.MkdirAll(filepath.Dir(m.seenPath("studio")), 0o700)
	b, _ := json.Marshal(map[string]machines.Answer{"k1": {Key: "k1", At: m.clock().UTC()}, "k2": {Key: "k2", At: m.clock().UTC()}})
	os.WriteFile(m.seenPath("studio"), b, 0o600)

	w := act(m, call("k1"))
	var a machines.Answer
	_ = json.Unmarshal(w.Body.Bytes(), &a)
	want := `{"error":"attic stopped while it ran this call, so it may have run: it was not run again"}`
	if w.Code != http.StatusOK || a.Code != http.StatusConflict || string(a.Body) != want {
		t.Fatalf("live: %d %s", w.Code, w.Body)
	}
	code, answers := outbox(m, call("k2"), call("k3"))
	if code != http.StatusOK || len(answers) != 2 || answers[0].Code != http.StatusConflict || answers[1].Code != http.StatusNoContent {
		t.Fatalf("outbox: %d %+v", code, answers)
	}
	if len(*ran) != 1 || (*ran)[0] != "k3" {
		t.Fatalf("ran: %v", *ran)
	}
	// Asked again: the same answer, still not run.
	if _, answers := outbox(m, call("k1")); len(answers) != 1 || answers[0].Code != http.StatusConflict || len(*ran) != 1 {
		t.Fatalf("again: %+v, ran %v", answers, *ran)
	}
	if seen, _ := m.loadSeen("studio"); seen["k1"].Code != http.StatusConflict {
		t.Fatal("the unsure answer wasn't kept")
	}
}

// A call whose key can't be kept doesn't run: live, the sender gets an
// error and keeps it in its outbox; from the outbox, that call and the ones
// after it stay there for the next try.
func TestCallNotKeptIsNotRun(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	m, ran := receiver(t)
	dir := filepath.Dir(m.seenPath("studio"))
	os.MkdirAll(dir, 0o700)
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	if w := act(m, call("k1")); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("act: %d %s", w.Code, w.Body)
	}
	if code, answers := outbox(m, call("k2"), call("k3")); code != http.StatusOK || len(answers) != 0 {
		t.Fatalf("outbox: %d %+v", code, answers)
	}
	if len(*ran) != 0 {
		t.Fatalf("ran: %v", *ran)
	}
	os.Chmod(dir, 0o700)
	if code, answers := outbox(m, call("k1"), call("k2"), call("k3")); code != http.StatusOK || len(answers) != 3 || len(*ran) != 3 {
		t.Fatalf("after: %d %+v, ran %v", code, answers, *ran)
	}
}

// Every file node writes goes through filestore: whole or not at all,
// owner-only. No other writer is left in the package.
func TestNodeFilesGoThroughFilestore(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		for name, f := range p.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); ok && (x.Name == "os" || x.Name == "ioutil") {
					switch sel.Sel.Name {
					case "WriteFile", "Rename", "Create", "OpenFile", "CreateTemp", "Link", "Symlink":
						t.Errorf("%s: %s.%s: write through filestore", name, x.Name, sel.Sel.Name)
					}
				}
				return true
			})
		}
	}

	m, _ := receiver(t)
	m.Path = filepath.Join(m.Dir, "machines.json")
	if err := m.put(Machine{Name: "studio", Address: "192.0.2.10:7341"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Enqueue("studio", "local", "POST", "/v1/agents/k3f9a2/interrupt", nil); err != nil {
		t.Fatal(err)
	}
	act(m, call("k1"))
	m.saveRemote("studio", &remoteSet{Agents: nil})
	n := 0
	_ = filepath.WalkDir(m.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		fi, _ := d.Info()
		if fi.Mode().Perm() != 0o600 || strings.Contains(d.Name(), ".tmp") {
			t.Errorf("%s: %v", strings.TrimPrefix(p, m.Dir), fi.Mode().Perm())
		}
		return nil
	})
	if n != 5 { // machines.json, the call, seq, outbox-seen, remote-agents
		t.Errorf("%d files", n)
	}
}

// machines.json that doesn't read is set aside, never taken for an empty
// workspace and written over: the keys it held stay on disk.
func TestUnreadableMachinesFileSetAside(t *testing.T) {
	m := &Manager{Name: "attic"}
	m.Path = filepath.Join(t.TempDir(), "machines.json")
	os.WriteFile(m.Path, []byte(`{"studio": {"name": "studio", "key": "cut sh`), 0o600)
	if l := m.List(); len(l) != 0 {
		t.Fatalf("list: %+v", l)
	}
	if err := m.put(Machine{Name: "garage"}); err != nil {
		t.Fatal(err)
	}
	aside, _ := filepath.Glob(m.Path + ".bad-*")
	if len(aside) != 1 {
		t.Fatalf("set aside: %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); !strings.Contains(string(b), "cut sh") {
		t.Fatalf("aside: %s", b)
	}
}

// A call whose key can't be kept stops the batch there: the calls after it
// don't run in its place (they'd run out of order), and the next try runs
// all of them in order. Only the first save fails here.
func TestCallNotKeptStopsTheBatch(t *testing.T) {
	m, ran := receiver(t)
	failed := false
	m.writeSeen = func(path string, v any) error {
		if !failed {
			failed = true
			return fs.ErrPermission
		}
		return writeJSONFile(path, v)
	}
	if code, answers := outbox(m, call("k1"), call("k2"), call("k3")); code != http.StatusOK || len(answers) != 0 || len(*ran) != 0 {
		t.Fatalf("first try: %d %+v, ran %v", code, answers, *ran)
	}
	if _, answers := outbox(m, call("k1"), call("k2"), call("k3")); len(answers) != 3 || strings.Join(*ran, ",") != "k1,k2,k3" {
		t.Fatalf("next try: %+v, ran %v", answers, *ran)
	}
}

// machines.json this machine can't read (but could write over) is never
// saved over: a change fails, the workspace keeps the machines it last
// read, and the file holds them when it reads again.
func TestMachinesFileThatDoesntReadIsNotSavedOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	m := &Manager{Name: "attic"}
	m.Path = filepath.Join(t.TempDir(), "machines.json")
	if err := m.put(Machine{Name: "studio", Address: "192.0.2.10:7341"}); err != nil {
		t.Fatal(err)
	}
	os.Chmod(m.Path, 0o000)
	t.Cleanup(func() { os.Chmod(m.Path, 0o600) })
	if err := m.put(Machine{Name: "garage"}); err == nil {
		t.Fatal("put saved over a file it couldn't read")
	}
	if err := m.SetAddress("studio", "192.0.2.11:7341"); err == nil {
		t.Fatal("SetAddress saved over a file it couldn't read")
	}
	if l := m.List(); len(l) != 1 || l[0].Name != "studio" {
		t.Fatalf("list while it can't be read: %+v", l)
	}
	os.Chmod(m.Path, 0o600)
	if l := m.List(); len(l) != 1 || l[0].Address != "192.0.2.10:7341" {
		t.Fatalf("after: %+v", l)
	}
	if aside, _ := filepath.Glob(m.Path + ".bad-*"); len(aside) != 0 {
		t.Fatalf("set aside: %v", aside)
	}
}

// Removing a machine while machines.json can't be read: its device goes at
// once (no rights left), the removal says it couldn't drop the entry, and
// removing it again once the file reads clears it.
func TestRemoveWhileMachinesFileCantBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	dir := t.TempDir()
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	if err := reg.AddNode("studio", access.Admin, "aa01", "fp", ""); err != nil {
		t.Fatal(err)
	}
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "attic")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: "attic", CA: ca, Path: filepath.Join(dir, "machines.json"), Devices: reg,
		Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
	m.Dir = dir
	if err := m.put(Machine{Name: "studio", Address: "192.0.2.10:7341", CAFingerprint: "fp"}); err != nil {
		t.Fatal(err)
	}
	os.Chmod(m.Path, 0o000)
	_, err = m.Remove(context.Background(), "studio")
	os.Chmod(m.Path, 0o600)
	if err == nil {
		t.Fatal("Remove said it removed studio, but machines.json couldn't be written")
	}
	if _, ok := reg.Get("studio"); ok {
		t.Fatal("studio's device stayed")
	}
	if _, err := m.Remove(context.Background(), "studio"); err != nil {
		t.Fatalf("again: %v", err)
	}
	if _, ok := m.Get("studio"); ok {
		t.Fatal("still listed")
	}
}
