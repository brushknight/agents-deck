// Package hats keeps the hats set by hand in config.json ("hats", by
// folder) and gives every agent its hat by the rules in domain/hats. It
// reads the file again only when it changes, and edits it through
// config.json's one owner (configfile, a repository.ConfigRepository).
package hats

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// The rules, under the names this package has always had (domain/hats).
var (
	Shapes = hats.Shapes
	Colors = hats.Colors
)

// None is the shape for "no hat".
const None = hats.None

// Override is a manual choice for one folder.
type Override = hats.Override

// Auto picks the hat for a working folder (hats.Auto).
func Auto(folder string) model.Hat { return hats.Auto(folder) }

// Clean normalizes a folder key (hats.Clean).
func Clean(folder string) string { return hats.Clean(folder) }

// Validate checks a shape and colour (hats.Validate).
func Validate(shape, color string) error { return hats.Validate(shape, color) }

// Book holds the overrides from config.json, re-read when the file changes.
type Book struct {
	Path string // config.json

	mu    sync.Mutex
	mtime time.Time
	size  int64
	over  map[string]Override
}

// config is config.json's one owner in this process.
func (b *Book) config() repository.ConfigRepository { return configfile.At(b.Path) }

// For is the hat an agent working in folder wears (nil: no hat).
func (b *Book) For(folder string) *model.Hat {
	if folder == "" {
		return nil
	}
	return hats.For(folder, b.overrides())
}

// HatFor is For: the book is the deck's hats source.
func (b *Book) HatFor(cwd string) *model.Hat { return b.For(cwd) }

// Overrides returns a copy of every manual choice, by folder.
func (b *Book) Overrides() map[string]Override {
	out := map[string]Override{}
	for k, v := range b.overrides() {
		out[k] = v
	}
	return out
}

func (b *Book) overrides() map[string]Override {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, err := os.Stat(b.Path)
	if err != nil || b.config().Broken() != nil { // none, or not to be half read
		b.over, b.mtime, b.size = nil, time.Time{}, 0
		return nil
	}
	if b.over != nil && st.ModTime().Equal(b.mtime) && st.Size() == b.size {
		return b.over
	}
	var c struct {
		Hats map[string]Override `json:"hats"`
	}
	if raw, err := os.ReadFile(b.Path); err == nil {
		_ = json.Unmarshal(raw, &c)
	}
	b.over = hats.Keep(c.Hats)
	b.mtime, b.size = st.ModTime(), st.Size()
	return b.over
}

// Set stores a manual hat for folder (auto: removes it), keeping every other
// key of config.json. It edits through config.json's one owner (configfile).
func (b *Book) Set(folder, shape, color string, auto bool) error {
	if err := hats.CheckSet(folder, shape, color, auto); err != nil {
		return err
	}
	err := b.config().Edit(func(cfg map[string]any) error {
		all := map[string]Override{}
		configfile.Decode(cfg, "hats", &all)
		all = hats.Set(all, folder, shape, color, auto) // "hats": null reads as none
		if len(all) == 0 {
			delete(cfg, "hats")
		} else {
			cfg["hats"] = all
		}
		return nil
	})
	b.mu.Lock()
	b.over = nil // re-read on the next lookup
	b.mu.Unlock()
	return err
}

// Folders lists the overridden folders, sorted.
func (b *Book) Folders() []string {
	var out []string
	for k := range b.overrides() {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
