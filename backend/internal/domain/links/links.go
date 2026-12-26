// Package links holds the links between agents: pairs of agent ids, with no
// direction and no type. Nothing is worked out from them: the agent map draws
// a line per link, from the tile higher on the map, and the edit rule
// (domain/link) compares the two ranks. The book keeps them in memory; the
// file store keeps links.json (filestore.OpenLinks).
package links

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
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

// Book is the links in memory, saved on every change when it has a saver.
// It tells whoever OnChange names about every saved change.
type Book struct {
	save    func([]byte) error // nil = memory only (demo, tests)
	mu      sync.Mutex
	links   []Pair // sorted, no repeats
	changed func() // nil: nobody is told
}

// New is a book holding links (as Parse gives them), that calls save with
// the file's new bytes on every change (nil keeps the links in memory only).
func New(links []Pair, save func([]byte) error) *Book {
	if links == nil {
		links = []Pair{}
	}
	return &Book{save: save, links: links}
}

// Open is a book kept in memory only (path ""). A book kept in links.json
// opens with filestore.OpenLinks.
func Open(path string) (*Book, error) {
	if path != "" {
		return New(nil, nil), errors.New("links: a book in a file opens with filestore.OpenLinks")
	}
	return New(nil, nil), nil
}

// Parse reads the bytes of a links file (name is for the errors): each pair
// once, sorted.
func Parse(name string, raw []byte) ([]Pair, error) {
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if f.Version != Version {
		return nil, fmt.Errorf("%s: version %d, this deck reads %d", name, f.Version, Version)
	}
	if len(f.Links) > Max {
		return nil, fmt.Errorf("%s: %d links, at most %d", name, len(f.Links), Max)
	}
	seen := map[Pair]bool{}
	for _, l := range f.Links {
		p, err := NewPair(l[0], l[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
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
// otherwise the result is saved, kept, and the change told (OnChange).
func (b *Book) change(fn func([]Pair) ([]Pair, error)) (bool, error) {
	b.mu.Lock()
	next, err := fn(slices.Clone(b.links))
	if err != nil || next == nil {
		b.mu.Unlock()
		return false, err
	}
	if b.save != nil {
		raw, _ := json.MarshalIndent(File{Version: Version, Links: next}, "", "  ")
		if err := b.save(append(raw, '\n')); err != nil {
			b.mu.Unlock()
			return false, err
		}
	}
	b.links = next
	tell := b.changed
	b.mu.Unlock()
	if tell != nil {
		tell()
	}
	return true, nil
}

// Reload replaces the links with what load gives, without saving them:
// the links were changed where they are kept (on another machine, through
// the shared feed). load runs under the book's lock, so no change here
// goes in between reading and replacing. Pairs that aren't links are
// dropped, repeats too. Whoever OnChange names is told when the links
// changed. An error from load keeps the links as they were.
func (b *Book) Reload(load func() ([]Pair, error)) error {
	b.mu.Lock()
	in, err := load()
	if err != nil {
		b.mu.Unlock()
		return err
	}
	seen := map[Pair]bool{}
	next := []Pair{}
	for _, l := range in {
		p, err := NewPair(l[0], l[1])
		if err == nil && !seen[p] {
			seen[p] = true
			next = append(next, p)
		}
	}
	sortPairs(next)
	if slices.Equal(next, b.links) {
		b.mu.Unlock()
		return nil
	}
	b.links = next
	tell := b.changed
	b.mu.Unlock()
	if tell != nil {
		tell()
	}
	return nil
}

// OnChange names who is told after each saved change: serve hands the
// deck's notifier (its map.links topic). It never waits.
func (b *Book) OnChange(tell func()) {
	b.mu.Lock()
	b.changed = tell
	b.mu.Unlock()
}

func comparePairs(x, y Pair) int {
	if c := cmp.Compare(x[0], y[0]); c != 0 {
		return c
	}
	return cmp.Compare(x[1], y[1])
}

func sortPairs(ls []Pair) { slices.SortFunc(ls, comparePairs) }
