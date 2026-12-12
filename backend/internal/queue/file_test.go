package queue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A prompt-queue.json that doesn't parse is set aside, so the next Add
// can't overwrite the prompts in it.
func TestBrokenFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prompt-queue.json")
	q := Open(path)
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
	again := Open(path)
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
