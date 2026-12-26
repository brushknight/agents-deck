package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// feedSender is a manager with a feed and one other machine, attic, whose
// /node/v1/feed answers code; it counts the batches attic gets.
func feedSender(t *testing.T, code int) (*Manager, *atomic.Int64) {
	t.Helper()
	var got atomic.Int64
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/node/v1/feed") {
			got.Add(1)
			writeErr(w, code, "no")
		}
	}))
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	m := &Manager{Name: "studio", Path: filepath.Join(dir, "machines.json")}
	m.Dir = dir
	if err := m.put(Machine{Name: "attic", Address: strings.TrimPrefix(ts.URL, "https://")}); err != nil {
		t.Fatal(err)
	}
	m.peer("attic").client = ts.Client()
	m.tm = current()
	db, err := feeddb.Open(filepath.Join(dir, feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(db, m.HLC(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	m.Feed = f
	if err := f.Put("project", "p1/name", "web"); err != nil {
		t.Fatal(err)
	}
	return m, &got
}

// A machine without a feed (404) is asked once, then skipped without an
// error (no 1-second retry loop) until it comes back from out of reach.
func TestFeedSkipsAMachineWithoutOne(t *testing.T) {
	m, got := feedSender(t, http.StatusNotFound)
	for range 5 {
		if _, err := m.pushFeed(context.Background(), "attic"); err != nil {
			t.Fatalf("a 404 is an error for the link loop: %v", err)
		}
	}
	if got.Load() != 1 {
		t.Fatalf("attic was sent %d batches, want 1", got.Load())
	}
	// Out of reach and back: asked again.
	m.lmu.Lock()
	m.peer("attic").lastOK = time.Time{}
	m.lmu.Unlock()
	m.watch()
	_, _ = m.pushFeed(context.Background(), "attic")
	if got.Load() != 2 {
		t.Fatalf("after reconnecting attic was sent %d batches in all, want 2", got.Load())
	}
}

// A batch refused with 400 holds the feed for that machine for
// BackoffMax, without an error that would shorten the loop's wait.
func TestFeedBacksOffOnARefusal(t *testing.T) {
	m, got := feedSender(t, http.StatusBadRequest)
	for range 5 {
		if _, err := m.pushFeed(context.Background(), "attic"); err != nil {
			t.Fatalf("a 400 is an error for the link loop: %v", err)
		}
	}
	if got.Load() != 1 {
		t.Fatalf("attic was sent %d batches, want 1 until the hold ends", got.Load())
	}
	m.SetClock(func() time.Time { return time.Now().Add(m.tm.backoffMax + time.Second) })
	_, _ = m.pushFeed(context.Background(), "attic")
	if got.Load() != 2 {
		t.Fatalf("after the hold attic was sent %d batches in all, want 2", got.Load())
	}
}

// A 425 (the other machine wants this machine's copy first) is retried
// soon: an error for the loop's short wait, no hold, no reset.
func TestFeedRetriesSoonOn425(t *testing.T) {
	m, got := feedSender(t, http.StatusTooEarly)
	epoch := m.Feed.Epoch()
	for range 3 {
		if _, err := m.pushFeed(context.Background(), "attic"); !errors.Is(err, errBehind) {
			t.Fatalf("a 425: %v, want errBehind (try again soon)", err)
		}
	}
	if got.Load() != 3 {
		t.Fatalf("attic was sent %d batches, want 3: a 425 holds nothing", got.Load())
	}
	if m.Feed.Epoch() != epoch {
		t.Fatal("a 425 reset the feed")
	}
}
