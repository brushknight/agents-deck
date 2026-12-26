package records

import (
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
)

// linksKey is the one set of links: elements "<a> <b>", each a workspace
// id (IDs), the smaller first.
const linksKey = "pairs"

// Links keeps a links.Book on the feed: the book's saves go to the set
// (collection "link", key "pairs") and Reload brings what other machines
// changed into the book. A link is an element of an add-wins set, so two
// machines linking at the same time keep both, and a link made on one
// while the other removes it stays.
type Links struct {
	feed Feed
	ids  IDs
	book *links.Book
	// base is the set as the book last read or wrote it, in workspace
	// ids. Read and written under the book's lock (its save and Reload).
	base []links.Pair
	// shown is the ids the book was last loaded with (one view of the
	// machines, MachineIDs.Fixed): a save turns the book's links back with
	// the same view, so a machine met in between doesn't make its links
	// look removed. Under the book's lock too.
	shown IDs
}

// OpenLinks is a book of the links on f, its ids turned by ids. The book
// saves every change to the feed.
func OpenLinks(f Feed, ids IDs) (*links.Book, *Links, error) {
	l := &Links{feed: f, ids: ids}
	pairs, err := l.load()
	l.book = links.New(pairs, l.save)
	return l.book, l, err
}

// globalPair is a link in workspace ids, the smaller first; false when an
// end can't be turned.
func globalPair(ids IDs, p links.Pair) (links.Pair, bool) {
	a, ok1 := ids.Global(p[0])
	b, ok2 := ids.Global(p[1])
	if !ok1 || !ok2 || a == b {
		return links.Pair{}, false
	}
	if b < a {
		a, b = b, a
	}
	return links.Pair{a, b}, true
}

// load reads the set: base in workspace ids, and the links this machine
// can show, in its ids.
func (l *Links) load() ([]links.Pair, error) {
	elems, err := l.feed.Members(CollLinks, linksKey)
	if err != nil {
		return nil, err
	}
	l.base = l.base[:0]
	ids := fixed(l.ids)
	l.shown = ids
	var local []links.Pair
	for _, e := range elems {
		a, b, ok := strings.Cut(e, " ")
		if !ok {
			continue
		}
		l.base = append(l.base, links.Pair{a, b})
		la, ok1 := ids.Local(a)
		lb, ok2 := ids.Local(b)
		if ok1 && ok2 {
			if p, err := links.NewPair(la, lb); err == nil {
				local = append(local, p)
			}
		}
	}
	return local, nil
}

// save is the book's saver: the links it now holds (a links file's bytes)
// against base, each added or removed on the feed. Links between agents of
// a machine this one doesn't know are left as they are.
func (l *Links) save(raw []byte) error {
	ps, err := links.Parse("links", raw)
	if err != nil {
		return err
	}
	ids := l.shown
	if ids == nil {
		ids = fixed(l.ids)
	}
	var next []links.Pair
	for _, p := range ps {
		if g, ok := globalPair(ids, p); ok && !slices.Contains(next, g) {
			next = append(next, g)
		}
	}
	for _, b := range l.base {
		_, ok1 := ids.Local(b[0])
		_, ok2 := ids.Local(b[1])
		if (!ok1 || !ok2) && !slices.Contains(next, b) { // not in the book: not removed from it either
			next = append(next, b)
		}
	}
	var ops []feed.Op
	for _, p := range next {
		if !slices.Contains(l.base, p) {
			ops = append(ops, feed.AddOp(CollLinks, linksKey, p[0]+" "+p[1]))
		}
	}
	for _, p := range l.base {
		if !slices.Contains(next, p) {
			ops = append(ops, feed.RemoveOp(CollLinks, linksKey, p[0]+" "+p[1]))
		}
	}
	if err := l.feed.Do(ops...); err != nil {
		return err
	}
	l.base = next
	return nil
}

// Reload brings the set on the feed into the book.
func (l *Links) Reload() error { return l.book.Reload(l.load) }

// Import adds links kept before the feed (links.json, in this machine's
// ids) to the set: those already there are left, so importing twice adds
// nothing. It says how many it added and how many it couldn't turn into
// workspace ids (agents of a machine this one doesn't know now).
func (l *Links) Import(pairs []links.Pair) (added, skipped int, err error) {
	have, err := l.feed.Members(CollLinks, linksKey)
	if err != nil {
		return 0, 0, err
	}
	ids := fixed(l.ids)
	var ops []feed.Op
	for _, p := range pairs {
		g, ok := globalPair(ids, p)
		if !ok {
			skipped++
			continue
		}
		e := g[0] + " " + g[1]
		if !slices.Contains(have, e) {
			have = append(have, e)
			ops = append(ops, feed.AddOp(CollLinks, linksKey, e))
			added++
		}
	}
	return added, skipped, l.feed.Do(ops...)
}
