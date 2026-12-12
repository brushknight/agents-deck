// Package configfile is the one owner of config.json in this process. The
// service, its admin page, hats, accounts and the CLI (when the service is
// stopped) all edit it through File.Edit: one lock, the whole file read,
// changed and written back under it, so no edit undoes another's. Keys no
// one here knows stay as they are.
package configfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// File is one config.json. Get it with At.
type File struct {
	path string
	mu   sync.Mutex
}

var files sync.Map // clean path -> *File

// At is the File for path: the same one for every caller in this process,
// so all of them share its lock.
func At(path string) *File {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	f, _ := files.LoadOrStore(filepath.Clean(path), &File{path: filepath.Clean(path)})
	return f.(*File)
}

// Path is where the file is.
func (f *File) Path() string { return f.path }

// Read is the whole file. A file that is missing, or isn't JSON, reads as
// empty (an edit then refuses, so the file is kept).
func (f *File) Read() map[string]any {
	cfg, _ := f.read()
	return cfg
}

func (f *File) read() (map[string]any, error) {
	cfg := map[string]any{}
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("config.json can't be read: %v", err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return map[string]any{}, fmt.Errorf("config.json is not valid JSON: %v", err)
	}
	if cfg == nil { // the file holds null
		cfg = map[string]any{}
	}
	return cfg, nil
}

// Edit reads the file, lets fn change its keys and writes it back, all
// under the file's lock: fn decides on what the file holds now. An error
// from fn, or a file that isn't JSON, leaves the file as it is.
func (f *File) Edit(fn func(cfg map[string]any) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg, err := f.read()
	if err != nil {
		return err
	}
	if err := fn(cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	return filestore.WriteJSON(f.path, cfg)
}

// Decode reads cfg[key] into v (a pointer), through JSON: v keeps what it
// holds when the key is missing or of another shape.
func Decode(cfg map[string]any, key string, v any) {
	raw, ok := cfg[key]
	if !ok {
		return
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, v)
}
