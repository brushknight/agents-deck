// Package links holds the links between agents (links.json in the data
// folder): pairs of agent ids, with no direction and no type. Nothing is
// worked out from them: the agent map draws a line per link, with the end
// of higher rank on top, and the edit rule compares the two ranks.
package links

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// Version is the links file format this deck reads and writes.
const Version = 1

// Max is the most links the file holds.
const Max = 2000

// Pair is one link: two agent ids, the smaller first, so a link is stored
// once whichever way round it was made.
type Pair [2]string

// File is links.json: {"version": 1, "links": [["a", "b"]]}.
type File struct {
	Version int    `json:"version"`
	Links   []Pair `json:"links"`
}

var (
	ErrSelf = errors.New("an agent can't be linked with itself")
	ErrFull = fmt.Errorf("there are %d links already, the most there can be", Max)
)

// NewPair is the link between a and b, checked: two different ids shaped
// like agent ids.
func NewPair(a, b string) (Pair, error) {
	for _, id := range []string{a, b} {
		if !model.ValidID(id) {
			return Pair{}, fmt.Errorf("%q isn't an agent id", id)
		}
	}
	if a == b {
		return Pair{}, ErrSelf
	}
	if b < a {
		a, b = b, a
	}
	return Pair{a, b}, nil
}

// Other is the end of p that isn't id ("" if id isn't on it).
func (p Pair) Other(id string) string {
	switch id {
	case p[0]:
		return p[1]
	case p[1]:
		return p[0]
	}
	return ""
}

// Book is the links file on disk and in memory. Subscribers hear about every
// saved change.
type Book struct {
	path  string // "" = memory only (demo, tests)
	mu    sync.Mutex
	links []Pair // sorted, no repeats
	subs  map[chan struct{}]bool
}

// Open reads the links file at path ("" keeps the links in memory only). A
// missing file is no links. A file that can't be read is kept beside it as
// links.json.bad-<unix time> (mode 0600) and the book starts empty, so the
// next save can't wipe the links in it; the error says where it went.
func Open(path string) (*Book, error) {
	b := &Book{path: path, links: []Pair{}, subs: map[chan struct{}]bool{}}
	if path == "" {
		return b, nil
	}
	links, err := read(path)
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		bad := fmt.Sprintf("%s.bad-%d", path, time.Now().Unix())
		if rerr := os.Rename(path, bad); rerr != nil {
			return b, fmt.Errorf("%w (and keeping it failed: %v)", err, rerr)
		}
		_ = os.Chmod(bad, 0o600)
		return b, fmt.Errorf("%w: kept as %s, starting with no links", err, filepath.Base(bad))
	}
	b.links = links
	return b, nil
}

// read is the links in the file at path, each pair once, sorted.
func read(path string) ([]Pair, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if f.Version != Version {
		return nil, fmt.Errorf("%s: version %d, this deck reads %d", filepath.Base(path), f.Version, Version)
	}
	if len(f.Links) > Max {
		return nil, fmt.Errorf("%s: %d links, at most %d", filepath.Base(path), len(f.Links), Max)
	}
	seen := map[Pair]bool{}
	for _, l := range f.Links {
		p, err := NewPair(l[0], l[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		seen[p] = true
	}
	out := []Pair{}
	for p := range seen {
		out = append(out, p)
	}
	sortPairs(out)
	return out, nil
}

// All is every link, sorted.
func (b *Book) All() []Pair {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.links)
}

// Of is the agents linked with id, sorted.
func (b *Book) Of(id string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, p := range b.links {
		if o := p.Other(id); o != "" {
			out = append(out, o)
		}
	}
	slices.Sort(out)
	return out
}

// Link links a and b and saves the file. It says false when they were
// linked already (nothing is saved then).
func (b *Book) Link(a, c string) (bool, error) {
	p, err := NewPair(a, c)
	if err != nil {
		return false, err
	}
	return b.change(func(ls []Pair) ([]Pair, error) {
		if _, ok := slices.BinarySearchFunc(ls, p, comparePairs); ok {
			return nil, nil
		}
		if len(ls) >= Max {
			return nil, ErrFull
		}
		ls = append(ls, p)
		sortPairs(ls)
		return ls, nil
	})
}

// Unlink removes the link between a and b and saves the file. It says false
// when there was none.
func (b *Book) Unlink(a, c string) (bool, error) {
	p, err := NewPair(a, c)
	if err != nil {
		return false, err
	}
	return b.change(func(ls []Pair) ([]Pair, error) {
		i, ok := slices.BinarySearchFunc(ls, p, comparePairs)
		if !ok {
			return nil, nil
		}
		return slices.Delete(ls, i, i+1), nil
	})
}

// Drop removes every link of id (the agent was removed) and saves the file.
// It says how many went. Only agents of this deck are dropped: the links of
// an agent mirrored from another machine stay when it goes away, so they come
// back with it (and outlive it if it never does).
func (b *Book) Drop(id string) (int, error) {
	n := 0
	_, err := b.change(func(ls []Pair) ([]Pair, error) {
		kept := ls[:0]
		for _, p := range ls {
			if p.Other(id) == "" {
				kept = append(kept, p)
			}
		}
		if n = len(ls) - len(kept); n == 0 {
			return nil, nil
		}
		return kept, nil
	})
	return n, err
}

// change applies fn to a copy of the links. A nil result changes nothing;
// otherwise the result is saved (mode 0600), kept, and every subscriber
// told.
func (b *Book) change(fn func([]Pair) ([]Pair, error)) (bool, error) {
	b.mu.Lock()
	next, err := fn(slices.Clone(b.links))
	if err != nil || next == nil {
		b.mu.Unlock()
		return false, err
	}
	if b.path != "" {
		raw, _ := json.MarshalIndent(File{Version: Version, Links: next}, "", "  ")
		if err := writeFile(b.path, append(raw, '\n')); err != nil {
			b.mu.Unlock()
			return false, err
		}
	}
	b.links = next
	subs := make([]chan struct{}, 0, len(b.subs))
	for c := range b.subs {
		subs = append(subs, c)
	}
	b.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- struct{}{}:
		default: // it has a change waiting already
		}
	}
	return true, nil
}

// Subscribe returns a channel that gets a value after each saved change, and
// the function that stops it.
func (b *Book) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[c] = true
	b.mu.Unlock()
	return c, func() {
		b.mu.Lock()
		delete(b.subs, c)
		b.mu.Unlock()
	}
}

func comparePairs(x, y Pair) int {
	if c := cmp.Compare(x[0], y[0]); c != 0 {
		return c
	}
	return cmp.Compare(x[1], y[1])
}

func sortPairs(ls []Pair) { slices.SortFunc(ls, comparePairs) }

// writeFile replaces path with data atomically, readable by the owner only.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".links-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
