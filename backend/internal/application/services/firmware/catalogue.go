package firmware

import (
	"context"
	"errors"
	"sync"
	"time"

	rule "github.com/brushknight/agents-deck/backend/internal/domain/firmware"
)

// Releases is where the release catalogue and its images come from
// (firmware.Client): the latest release's boards, and a board's full image,
// downloaded and checked against the release's signed checksums.
type Releases interface {
	Latest(ctx context.Context) (rule.Catalog, error)
	Image(ctx context.Context, board, version string) (string, error)
}

// CatalogTTL is how long a catalogue read stays fresh: lists read it again
// in the background after that.
const CatalogTTL = 15 * time.Minute

// Catalogue keeps the latest release's catalogue in hand, so lists never
// wait for the network.
type Catalogue struct {
	source     func() Releases // nil answer: this service has no catalogue
	now        func() time.Time
	background func(func()) // runs a refresh after the request that asked for it

	mu   sync.Mutex
	last *rule.Catalog
	at   time.Time
	err  string
	busy bool
}

// NewCatalogue reads releases from source (asked each time: nil is none),
// the time from now, and refreshes through background.
func NewCatalogue(source func() Releases, now func() time.Time, background func(func())) *Catalogue {
	return &Catalogue{source: source, now: now, background: background}
}

// Cached is the last catalogue read and why the last read failed, without
// asking the network.
func (c *Catalogue) Cached() (*rule.Catalog, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last, c.err
}

// Refresh reads the latest release's catalogue in the background when the
// one in hand is old (lists never wait for the network).
func (c *Catalogue) Refresh() {
	if c.source() == nil {
		return
	}
	c.mu.Lock()
	if c.busy || (c.now().Sub(c.at) < CatalogTTL && c.at != time.Time{}) {
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()
	c.background(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = c.Load(ctx)
	})
}

// Load reads the latest release's catalogue now. When that fails and one is
// in hand, it answers that one.
func (c *Catalogue) Load(ctx context.Context) (rule.Catalog, error) {
	src := c.source()
	if src == nil {
		return rule.Catalog{}, errors.New("this service has no firmware catalog")
	}
	cat, err := src.Latest(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy, c.at = false, c.now()
	if err != nil {
		c.err = err.Error()
		if c.last != nil {
			return *c.last, nil // keep showing the last one
		}
		return rule.Catalog{}, err
	}
	c.last, c.err = &cat, ""
	return cat, nil
}

// Forget drops the catalogue in hand and keeps when it was read: lists say
// they are checking until the next refresh. For when the source changed
// (a copy without the release key, in tests).
func (c *Catalogue) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = nil
}
