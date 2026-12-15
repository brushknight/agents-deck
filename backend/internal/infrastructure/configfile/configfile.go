// Package configfile is the one owner of config.json in this process. The
// service, its admin page, hats, accounts and the CLI (when the service is
// stopped) all edit it through File.Edit: one lock, the whole file read,
// changed and written back under it, so no edit undoes another's. Keys no
// one here knows stay as they are.
//
// A process that started on a broken file marks it (MarkBroken). From then
// on, until the process ends, every reader gets its defaults and every edit
// is refused: nothing is half read from a file the deck couldn't read whole,
// and nothing writes over it before its owner fixes it.
package configfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

var _ repository.ConfigRepository = (*File)(nil)

// File is one config.json. Get it with At.
type File struct {
	path   string
	mu     sync.Mutex
	broken atomic.Pointer[error]                   // set by MarkBroken, for the life of the process
	check  atomic.Pointer[func(data []byte) error] // the typed read's own check (SetCheck)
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

// MarkBroken records that this process started on a broken file, and why.
// The first reason stays.
func (f *File) MarkBroken(why error) {
	if why != nil {
		f.broken.CompareAndSwap(nil, &why)
	}
}

// SetCheck gives the file the check the process's typed read makes (a
// value of the wrong type for a key it knows). A file that fails it is
// broken now, as at the start: read as empty, and every edit refused.
func (f *File) SetCheck(check func(data []byte) error) { f.check.Store(&check) }

// Broken is why the process started on a broken file, or nil.
func (f *File) Broken() error {
	if p := f.broken.Load(); p != nil {
		return *p
	}
	return nil
}

// Read is the whole file. A missing file reads as empty. So does a broken
// one: a file that can't be read, isn't a JSON object (null and an empty
// file too), fails the check (SetCheck) or links to nothing, and any file
// once it is marked broken; an edit then refuses, so the file is kept.
// Broken is decided on each read, not only at the start: a file that
// breaks while the service runs is never written over either.
func (f *File) Read() map[string]any {
	cfg, _ := f.read()
	return cfg
}

func (f *File) read() (map[string]any, error) {
	cfg := map[string]any{}
	if why := f.Broken(); why != nil {
		return cfg, fmt.Errorf("config.json was broken when the service started (%v): fix it, then restart the service", why)
	}
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(f.path); lerr != nil {
			return cfg, nil // no file at all: the first run
		}
		return cfg, errors.New("config.json links to a file that isn't there: fix it first")
	}
	if err != nil {
		return cfg, fmt.Errorf("config.json can't be read: %v", err)
	}
	if t := bytes.TrimSpace(b); len(t) == 0 || t[0] != '{' {
		return cfg, errors.New("config.json isn't a JSON object: fix it first")
	}
	if err := json.Unmarshal(b, &cfg); err != nil || cfg == nil {
		return map[string]any{}, fmt.Errorf("config.json is not valid JSON: %v", err)
	}
	if c := f.check.Load(); c != nil {
		if err := (*c)(b); err != nil {
			return map[string]any{}, fmt.Errorf("config.json is broken (%v): fix it first", err)
		}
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
