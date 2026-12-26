package configfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Edits from many writers at once all land, and keys no one knows survive.
func TestEditsDontUndoEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"someday": {"a": [1, 2]}, "term": "tmux"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Another caller's File for the same path shares the lock.
			f := At(filepath.Join(filepath.Dir(path), ".", "config.json"))
			if err := f.Edit(func(cfg map[string]any) error {
				cfg[fmt.Sprintf("k%d", i)] = i
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	cfg := At(path).Read()
	for i := range 20 {
		if cfg[fmt.Sprintf("k%d", i)] != float64(i) {
			t.Errorf("k%d lost: %v", i, cfg)
		}
	}
	var some struct{ A []int }
	Decode(cfg, "someday", &some)
	if len(some.A) != 2 || cfg["term"] != "tmux" {
		t.Errorf("unknown keys lost: %v", cfg)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no such mode
		t.Errorf("mode %v", st.Mode())
	}
}

// A file that isn't JSON is never replaced by an edit.
func TestBrokenFileIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"term": "tmux",`), 0o600)
	err := At(path).Edit(func(cfg map[string]any) error { cfg["x"] = 1; return nil })
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"term": "tmux",` {
		t.Errorf("file changed: %s", b)
	}
	if len(At(path).Read()) != 0 {
		t.Error("a broken file read as something")
	}
}

// A new file is made, folder and all.
func TestNewFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home", "config.json")
	if err := At(path).Edit(func(cfg map[string]any) error { cfg["term"] = "window"; return nil }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\n  \"term\": \"window\"\n}\n" {
		t.Errorf("file %q", b)
	}
}

// A file that breaks while the process runs (it started on a good one, so
// nothing is marked) is never written over: not an object, a link to
// nothing, or a value of the wrong type for the typed read (SetCheck).
func TestFileBrokenLaterIsKept(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"null": "null", "empty": "", "white space": " \n", "an array": `[{"term": "tmux"}]`,
		"a number": "5", "a wrong type": `{"term": 5, "mouse": "native"}`,
	}
	for name, body := range cases {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".json")
		f := At(path)
		f.SetCheck(func(b []byte) error {
			if strings.Contains(string(b), `"term": 5`) {
				return fmt.Errorf("term: not a string")
			}
			return nil
		})
		os.WriteFile(path, []byte(body), 0o600)
		if err := f.Edit(func(cfg map[string]any) error { cfg["term"] = "tmux"; return nil }); err == nil {
			t.Errorf("%s: edited", name)
		}
		if b, _ := os.ReadFile(path); string(b) != body {
			t.Errorf("%s: file is now %q", name, b)
		}
		if len(f.Read()) != 0 {
			t.Errorf("%s: read as %v", name, f.Read())
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(filepath.Join(dir, "nowhere.json"), link); err != nil {
		t.Fatal(err)
	}
	if err := At(link).Edit(func(cfg map[string]any) error { cfg["term"] = "tmux"; return nil }); err == nil {
		t.Error("a link to nothing: edited")
	}
	if _, err := os.Stat(filepath.Join(dir, "nowhere.json")); err == nil {
		t.Error("a link to nothing: its target was made")
	}
}
