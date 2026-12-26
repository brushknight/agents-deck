package filestore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
)

// OpenLinks reads the links file at path into a book that saves every change
// back to it (atomically, mode 0600). A missing file is no links. A file that
// can't be read is kept beside it as links.json.bad-<unix time> (mode 0600)
// and the book starts empty, so the next save can't wipe the links in it;
// the error says where it went.
//
// A path "" is a mistake (a book in memory is links.New(nil, nil)): the
// book it returns keeps its links in memory, and the error says so.
func OpenLinks(path string) (*links.Book, error) {
	if path == "" {
		return links.New(nil, nil), errors.New("links: no file to keep them in: keeping them in memory, they are lost at a restart")
	}
	save := func(data []byte) error { return Write(path, data) }
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return links.New(nil, save), nil
	}
	var ls []links.Pair
	if err == nil {
		ls, err = links.Parse(filepath.Base(path), raw)
	}
	if err != nil {
		b := links.New(nil, save)
		bad := SetAside(path, err)
		if bad.Aside == "" {
			return b, fmt.Errorf("%w (and keeping it failed)", bad.Err)
		}
		return b, fmt.Errorf("%w: kept as %s, starting with no links", err, filepath.Base(bad.Aside))
	}
	return links.New(ls, save), nil
}
