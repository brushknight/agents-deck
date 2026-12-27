package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// withFeed gives deck d a shared feed in its folder, as serve does.
func withFeed(t *testing.T, d *deck) *feed.Service {
	t.Helper()
	db, err := feeddb.Open(filepath.Join(d.dir, feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(db, d.s.Node.HLC(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	d.s.Node.Feed = f
	// Its feed key in its own key folder, bound by its CA, as serve does.
	sealer, err := pki.LoadFeedSealer(pki.FileKeystore{Dir: filepath.Join(d.dir, "keys")}, d.s.Node.CA, d.s.Node.Name)
	if err != nil {
		t.Fatal(err)
	}
	d.s.Node.FeedSealer = sealer
	d.s.Node.WireFeed()
	return f
}

// resets records why f was emptied, each time.
func resets(f *feed.Service) func() []feed.ResetReason {
	var mu sync.Mutex
	var got []feed.ResetReason
	f.OnReset(func(r feed.ResetReason) { mu.Lock(); got = append(got, r); mu.Unlock() })
	return func() []feed.ResetReason { mu.Lock(); defer mu.Unlock(); return append([]feed.ResetReason{}, got...) }
}

func value(f *feed.Service, coll, key string) string {
	l, _ := f.List(coll)
	return string(l[key])
}

// Over the real link: a write on one machine reaches the other; cut, both
// write the same key and each a set element; back, both hold the same.
func TestFeedOverTheLinkHealsAfterAPartition(t *testing.T) {
	fast(t)
	a, b, ra, rb, _ := pair(t)
	fa, fb := withFeed(t, a), withFeed(t, b)
	run(t, a)
	run(t, b)

	if err := fa.Put("project", "p1/name", "web"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "studio's write on attic", 2*time.Second, func() bool { return value(fb, "project", "p1/name") == `"web"` })
	// A value of "<" near the limit crosses the real link, and so does the
	// write after it.
	if err := fa.Put("note", "n", strings.Repeat("<", 60<<10)); err != nil {
		t.Fatal(err)
	}
	_ = fa.Put("note", "m", "after")
	waitFor(t, "the notes on attic", 2*time.Second, func() bool { l, _ := fb.List("note"); return len(l) == 2 })

	ra.down()
	rb.down()
	waitFor(t, "apart", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") && !reachable(b, "studio") })
	_ = fa.Put("project", "p1/name", "from studio")
	time.Sleep(5 * time.Millisecond)
	_ = fb.Put("project", "p1/name", "from attic") // later: wins
	_ = fa.Add("project", "p1/folders", "studio:/src/web")
	_ = fb.Add("project", "p1/folders", "attic:/srv/web")
	time.Sleep(300 * time.Millisecond)
	if value(fa, "project", "p1/name") != `"from studio"` {
		t.Fatal("a write crossed a cut link")
	}

	ra.up(t, ra.addr)
	rb.up(t, rb.addr)
	waitFor(t, "converged", node.BackoffMax+3*time.Second, func() bool {
		ma, _ := fa.Members("project", "p1/folders")
		mb, _ := fb.Members("project", "p1/folders")
		return value(fa, "project", "p1/name") == `"from attic"` && value(fb, "project", "p1/name") == `"from attic"` &&
			len(ma) == 2 && len(mb) == 2
	})
}

// POST /node/v1/feed: a batch with timestamps far ahead is answered 409
// and not kept; a batch that skips ahead is answered with what the
// machine has.
func TestFeedRouteRefusesAndCorrects(t *testing.T) {
	a, b, _, _, _ := pair(t)
	withFeed(t, a)
	fb := withFeed(t, b)
	x, _ := b.s.Node.Get("studio")
	c, err := b.s.Node.Client(x) // attic's certificate at studio
	if err != nil {
		t.Fatal(err)
	}
	postFeed := func(batch feed.Batch) (int, map[string]any) {
		body, _ := json.Marshal(batch)
		resp, err := c.Post("https://"+a.addr+"/node/v1/feed", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	// Sealed by attic: only an entry taken in moves the clock.
	ahead := replica.Entry{Kind: replica.Register, Collection: "project", Key: "k", Value: []byte(`1`),
		Stamp: clock.Timestamp{Wall: time.Now().Add(10 * time.Minute).UnixMilli(), Node: "attic"}}
	b.s.Node.FeedSealer.Seal(&ahead)
	code, _ := postFeed(feed.Batch{Epoch: fb.Epoch(), Upto: 1, Entries: []replica.Entry{ahead}})
	if code != http.StatusConflict {
		t.Fatalf("a batch 10 minutes ahead: %d, want 409", code)
	}
	if l, _ := a.s.Node.Feed.List("project"); len(l) != 0 {
		t.Fatalf("kept: %v", l)
	}
	code, out := postFeed(feed.Batch{Epoch: fb.Epoch(), From: 40, Upto: 41})
	if code != http.StatusOK || out["seq"] != float64(0) {
		t.Fatalf("a batch from 40 to a machine with nothing: %d %v, want 200 seq 0", code, out)
	}
	code, _ = postFeed(feed.Batch{Epoch: fb.Epoch(), Upto: 1, Entries: []replica.Entry{{Kind: "counter", Collection: "c", Key: "k"}}})
	if code != http.StatusBadRequest {
		t.Fatalf("a bad entry: %d, want 400", code)
	}
}

// Joining a workspace keeps the joining machine's feed, to be merged into
// the workspace; being removed and leaving start it empty; the machine
// that stays keeps its own.
func TestFeedOnJoinRemoveLeave(t *testing.T) {
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	b.s.Node.Dir = b.dir
	a.s.Node.Dir = a.dir
	fa, fb := withFeed(t, a), withFeed(t, b)
	why := resets(fb)
	_ = fa.Put("project", "p1/name", "web")
	_ = fb.Put("project", "p2/name", "attic's own, before joining")
	code, _, _ := a.s.Node.Invite()
	if _, err := b.s.Node.Join(context.Background(), a.addr, code); err != nil {
		t.Fatal(err)
	}
	if l, _ := fb.List("project"); len(l) != 1 {
		t.Fatalf("attic lost its own feed joining: %v", l)
	}

	// studio removes attic: attic is told, and starts empty; studio keeps its own.
	if told, err := a.s.Node.Remove(context.Background(), "attic"); err != nil || !told {
		t.Fatalf("remove: told %v, %v", told, err)
	}
	if l, _ := fb.List("project"); len(l) != 0 {
		t.Fatalf("attic kept its feed after being removed: %v", l)
	}
	if l, _ := fa.List("project"); len(l) != 1 { // nothing was exchanged: no link ran
		t.Fatalf("studio's feed after removing attic: %v", l)
	}

	// attic joins again and leaves: it starts empty, studio keeps its own.
	code, _, _ = a.s.Node.Invite()
	if _, err := b.s.Node.Join(context.Background(), a.addr, code); err != nil {
		t.Fatal(err)
	}
	_ = fb.Put("project", "p3/name", "site")
	if _, err := b.s.Node.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l, _ := fb.List("project"); len(l) != 0 {
		t.Fatalf("attic kept its feed after leaving: %v", l)
	}
	if got := why(); !reflect.DeepEqual(got, []feed.ResetReason{feed.ResetRemoved, feed.ResetLeft}) {
		t.Fatalf("attic's resets: %v, want removed then left (none for joining)", got)
	}
	if l, _ := fa.List("project"); len(l) != 1 {
		t.Fatalf("studio's feed after attic left: %v", l)
	}
}

// studio's only partner, attic, leaves; studio then joins laptop. studio
// never left anything, so its feed is kept, to be merged into laptop's
// workspace; no reset is told.
func TestFeedKeptOnJoinAfterAPartnerLeft(t *testing.T) {
	a, b, c := newDeck(t, "studio"), newDeck(t, "attic"), newDeck(t, "laptop")
	for _, d := range []*deck{a, b, c} {
		d.s.Node.Dir = d.dir
	}
	fa, fb, _ := withFeed(t, a), withFeed(t, b), withFeed(t, c)
	why := resets(fa)
	_ = fa.Put("project", "p", "studio's")
	code, _, _ := a.s.Node.Invite()
	if _, err := b.s.Node.Join(context.Background(), a.addr, code); err != nil {
		t.Fatal(err)
	}
	batch, _ := fa.Next("attic") // they exchanged: each knows the other's copy
	if _, err := fb.Apply("studio", batch); err != nil {
		t.Fatal(err)
	}
	batch, _ = fb.Next("studio")
	if _, err := fa.Apply("attic", batch); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Node.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	code, _, _ = c.s.Node.Invite()
	if _, err := a.s.Node.Join(context.Background(), c.addr, code); err != nil {
		t.Fatal(err)
	}
	if l, _ := fa.List("project"); len(l) != 1 {
		t.Fatalf("studio's feed after its partner left and it joined laptop: %v", l)
	}
	if got := why(); len(got) != 0 {
		t.Fatalf("studio's feed was reset: %v", got)
	}
}

// A push answered 410 (the other machine forgot this copy: this machine
// was removed while out of reach) starts this machine's feed empty, and
// the next push goes through.
func TestFeedResetOn410(t *testing.T) {
	fast(t)
	a, b, _, _, _ := pair(t)
	fa, fb := withFeed(t, a), withFeed(t, b)
	why := resets(fb)
	_ = fb.Put("project", "p1/name", "web")
	batch, _ := fb.Next("studio")
	if _, err := fa.Apply("attic", batch); err != nil {
		t.Fatal(err)
	}
	_ = fa.Forget("attic") // as if studio removed attic while attic was out of reach
	_ = fb.Put("project", "p2/name", "docs")
	old := fb.Epoch()
	run(t, a)
	run(t, b)
	// Emptied: a new copy (studio then sends back what it has, p1).
	waitFor(t, "attic starts over", 3*time.Second, func() bool { return len(why()) == 1 })
	if got := why(); !reflect.DeepEqual(got, []feed.ResetReason{feed.ResetStale}) {
		t.Fatalf("attic's resets: %v, want stale", got)
	}
	if fb.Epoch() == old {
		t.Fatal("attic's copy kept its epoch through the reset")
	}
	_ = fb.Put("project", "p3/name", "site")
	waitFor(t, "attic's new copy taken in", 3*time.Second, func() bool { return value(fa, "project", "p3/name") == `"site"` })
}

// Each machine used alone; studio collected a tombstone. attic joins and
// both links run: attic's push is taken in as it comes, and attic's own
// older project ends up on studio.
func TestFeedJoinerWithOlderDataOverTheLink(t *testing.T) {
	fast(t)
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	a.s.Node.Dir, b.s.Node.Dir = a.dir, b.dir
	fa, fb := withFeed(t, a), withFeed(t, b)
	_ = fb.Put("project", "old", "attic's")
	_ = fa.Delete("setting", "tmp")
	fa.TTL = 0
	if n, _ := fa.Collect(nil); n != 1 {
		t.Fatalf("collected %d", n)
	}
	code, _, _ := a.s.Node.Invite()
	if _, err := b.s.Node.Join(context.Background(), a.addr, code); err != nil {
		t.Fatal(err)
	}
	run(t, a)
	run(t, b)
	waitFor(t, "attic's older project on studio", 5*time.Second, func() bool { return value(fa, "project", "old") == `"attic's"` })
}
