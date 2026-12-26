package node

import (
	"context"
	"encoding/json"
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
	if err := m.put(Machine{Name: "attic", Address: strings.TrimPrefix(ts.URL, "https://"), Cert: "x"}); err != nil { // joined: it has a certificate
		t.Fatal(err)
	}
	m.peer("attic").client, m.peer("attic").clientCert = ts.Client(), "x"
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

// A machine without a feed (404) is asked once, then held without an
// error (no 1-second retry loop): asked again after FeedRetryMin, the wait
// doubling up to FeedRetryMax, and at once when it comes back from out of
// reach.
func TestFeedHoldsAMachineWithoutOne(t *testing.T) {
	m, got := feedSender(t, http.StatusNotFound)
	base := time.Now()
	at := func(d time.Duration) { m.SetClock(func() time.Time { return base.Add(d) }) }
	at(0)
	for range 5 {
		if _, err := m.pushFeed(context.Background(), "attic"); err != nil {
			t.Fatalf("a 404 is an error for the link loop: %v", err)
		}
	}
	if got.Load() != 1 {
		t.Fatalf("attic was sent %d batches, want 1", got.Load())
	}
	// Asked again after the wait, which doubles, up to its most.
	wait, elapsed := m.tm.feedRetryMin, time.Duration(0)
	for n := int64(2); n <= 8; n++ {
		at(elapsed + wait - time.Second)
		_, _ = m.pushFeed(context.Background(), "attic")
		if got.Load() != n-1 {
			t.Fatalf("attic asked again %s early", time.Second)
		}
		elapsed += wait
		at(elapsed)
		_, _ = m.pushFeed(context.Background(), "attic")
		if got.Load() != n {
			t.Fatalf("attic was sent %d batches after %s, want %d", got.Load(), elapsed, n)
		}
		wait = min(2*wait, m.tm.feedRetryMax)
	}
	if wait != m.tm.feedRetryMax {
		t.Fatalf("the wait grew to %s, want at most %s", wait, m.tm.feedRetryMax)
	}
	// Out of reach and back: asked again at once.
	m.lmu.Lock()
	m.peer("attic").lastOK = time.Time{}
	m.lmu.Unlock()
	m.watch()
	_, _ = m.pushFeed(context.Background(), "attic")
	if got.Load() != 9 {
		t.Fatalf("after reconnecting attic was sent %d batches in all, want 9", got.Load())
	}
}

// A machine without a feed that restarts within the heartbeats (never out
// of reach) with one gets the feed at its next heartbeat: its hello says it
// started again.
func TestFeedGoesToAMachineThatRestartsWithOne(t *testing.T) {
	var code atomic.Int64
	code.Store(http.StatusNotFound)
	var started atomic.Int64
	started.Store(1000)
	var batches atomic.Int64
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/node/v1/hello"):
			writeJSON(w, http.StatusOK, Hello{Name: "attic", Version: "1.0.0", Started: started.Load()})
		case strings.HasSuffix(r.URL.Path, "/node/v1/feed"):
			if c := int(code.Load()); c != http.StatusOK {
				writeErr(w, c, "no")
				return
			}
			batches.Add(1)
			writeJSON(w, http.StatusOK, feedAnswer{Epoch: "e", Seq: 0})
		}
	}))
	t.Cleanup(ts.Close)
	m, _ := feedSender(t, http.StatusNotFound)
	if err := m.put(Machine{Name: "attic", Address: strings.TrimPrefix(ts.URL, "https://"), Cert: "x"}); err != nil {
		t.Fatal(err)
	}
	m.peer("attic").client, m.peer("attic").clientCert = ts.Client(), "x"
	ctx := context.Background()
	if err := m.beat(ctx, "attic"); err != nil {
		t.Fatal(err)
	}
	_, _ = m.pushFeed(ctx, "attic") // 404: held
	code.Store(http.StatusOK)       // attic restarts, now with a feed
	if err := m.beat(ctx, "attic"); err != nil {
		t.Fatal(err)
	}
	if n, _ := m.pushFeed(ctx, "attic"); n != 0 || batches.Load() != 0 {
		t.Fatal("sent before attic said it restarted")
	}
	started.Store(2000)
	if err := m.beat(ctx, "attic"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pushFeed(ctx, "attic"); err != nil {
		t.Fatal(err)
	}
	if batches.Load() == 0 {
		t.Fatal("the feed didn't go to attic after it restarted with one")
	}
}

// A machine that comes back on another version is sent the whole feed
// again, once: its merge rules may differ (replica.Rules). One that only
// restarted gets only what it misses.
func TestFeedGoesAgainToAMachineOnANewVersion(t *testing.T) {
	var version atomic.Value
	version.Store("1.0.0")
	var started atomic.Int64
	started.Store(1000)
	var seq atomic.Int64
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/node/v1/hello"):
			writeJSON(w, http.StatusOK, Hello{Name: "attic", Version: version.Load().(string), Started: started.Load()})
		case strings.HasSuffix(r.URL.Path, "/node/v1/feed"):
			var b feed.Batch
			_ = json.NewDecoder(r.Body).Decode(&b)
			seq.Store(b.Upto)
			writeJSON(w, http.StatusOK, feedAnswer{Epoch: b.Epoch, Seq: b.Upto})
		}
	}))
	t.Cleanup(ts.Close)
	m, _ := feedSender(t, http.StatusOK)
	if err := m.put(Machine{Name: "attic", Address: strings.TrimPrefix(ts.URL, "https://"), Cert: "x"}); err != nil {
		t.Fatal(err)
	}
	m.peer("attic").client, m.peer("attic").clientCert = ts.Client(), "x"
	ctx := context.Background()
	push := func() int {
		t.Helper()
		if err := m.beat(ctx, "attic"); err != nil {
			t.Fatal(err)
		}
		n, err := m.pushFeed(ctx, "attic")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := push(); n != 1 {
		t.Fatalf("first push sent %d entries, want 1", n)
	}
	started.Store(2000) // a restart, same version
	if n := push(); n != 0 {
		t.Fatalf("after a restart on the same version %d entries went again", n)
	}
	version.Store("1.1.0")
	started.Store(3000)
	if n := push(); n != 1 {
		t.Fatalf("after an update %d entries went, want the whole feed (1)", n)
	}
	if n := push(); n != 0 {
		t.Fatalf("the whole feed went again at the next heartbeat (%d)", n)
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
