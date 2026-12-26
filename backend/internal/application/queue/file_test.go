package queue

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// A prompt-queue.json that doesn't parse is set aside, so the next Add
// can't overwrite the prompts in it.
func TestBrokenFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prompt-queue.json")
	q := Open(path, filestore.JSON{})
	q.Add("k3f9a2", "one", "web", false)
	q.Add("k3f9a2", "two", "web", false)
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cut := full[:len(full)-10]
	if err := os.WriteFile(path, cut, 0o600); err != nil {
		t.Fatal(err)
	}
	again := Open(path, filestore.JSON{})
	if n := again.Count("k3f9a2"); n != 0 {
		t.Errorf("read %d prompts from a broken file", n)
	}
	again.Add("k3f9a2", "three", "web", false)
	es, _ := os.ReadDir(dir)
	found := false
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "prompt-queue.json.bad-") {
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			found = string(b) == string(cut)
		}
	}
	if !found {
		t.Errorf("the broken file was not kept: %v", es)
	}
}

// A save that fails is returned, and the queue in memory stays as the file
// has it.
func TestSaveErrorsAreReturned(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write to")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "prompt-queue.json")
	q := Open(path, filestore.JSON{})
	one, _, _ := q.Add("k3f9a2", "one", "web", false)
	q.Add("k3f9a2", "two", "web", false)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)

	if ok, err := q.Send(one.ID, time.Now()); ok || err == nil {
		t.Errorf("send: %v %v", ok, err)
	}
	if n, _ := q.Next("k3f9a2"); n.ID != one.ID || len(q.Sent()) != 0 {
		t.Errorf("after a failed send: next %v, sent %v", n, q.Sent())
	}
	if gone, err := q.Drop("k3f9a2"); err == nil || len(gone) != 0 || q.Count("k3f9a2") != 2 {
		t.Errorf("drop: %v %v, %d left", gone, err, q.Count("k3f9a2"))
	}

	os.Chmod(dir, 0o700)
	if ok, err := q.Send(one.ID, time.Now()); !ok || err != nil {
		t.Fatalf("send: %v %v", ok, err)
	}
	os.Chmod(dir, 0o500)
	if err := q.Typed(one.ID, time.Now()); err == nil || q.Sent()[0].Typed != nil {
		t.Errorf("typed: %v, sent %v", err, q.Sent())
	}
	if err := q.PutBack(one); err == nil || len(q.Sent()) != 1 {
		t.Errorf("put back: %v, sent %v", err, q.Sent())
	}
	if err := q.Done(one.ID); err == nil || len(q.Sent()) != 1 {
		t.Errorf("done: %v, sent %v", err, q.Sent())
	}
	os.Chmod(dir, 0o700)
	if again := Open(path, filestore.JSON{}); len(again.Sent()) != 1 || again.Count("k3f9a2") != 1 {
		t.Errorf("the file: sent %v, %d waiting", again.Sent(), again.Count("k3f9a2"))
	}
}

// A sent prompt can't be cancelled, keeps its typed mark across a restart,
// loses it when put back, and goes with its agent's queue on a drop.
func TestSentPrompts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt-queue.json")
	q := Open(path, filestore.JSON{})
	one, _, _ := q.Add("k3f9a2", "one", "web", false)
	q.Add("k3f9a2", "two", "web", false)
	q.Send(one.ID, time.Now())
	if _, ok, _ := q.Cancel("k3f9a2", one.ID); ok || len(q.Sent()) != 1 {
		t.Fatalf("cancelled a sent prompt: sent %v", q.Sent())
	}
	if err := q.Typed(one.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	again := Open(path, filestore.JSON{})
	if l := again.Sent(); len(l) != 1 || l[0].Typed == nil || l[0].Sent == nil {
		t.Fatalf("after a restart: %+v", l)
	}
	again.PutBack(again.Sent()[0])
	if l := again.List("k3f9a2"); len(l) != 2 || l[0].ID != one.ID || l[0].Typed != nil || l[0].Sent != nil {
		t.Fatalf("put back: %+v", l)
	}
	again.Send(one.ID, time.Now())
	if gone, err := again.Drop("k3f9a2"); err != nil || len(gone) != 2 || len(again.Sent()) != 0 {
		t.Fatalf("drop: %v %v, sent %v", gone, err, again.Sent())
	}
}
