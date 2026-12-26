package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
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
	d.s.Node.WireFeed()
	return f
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
	ahead := clock.Timestamp{Wall: time.Now().Add(10 * time.Minute).UnixMilli(), Node: "attic"}
	code, _ := postFeed(feed.Batch{Epoch: fb.Epoch(), Upto: 1, Entries: []replica.Entry{
		{Kind: replica.Register, Collection: "project", Key: "k", Stamp: ahead, Value: []byte(`1`)}}})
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

// Joining a workspace, being removed from one and leaving one each start
// this machine's feed empty; the machine that stays keeps its own.
func TestFeedResetOnJoinRemoveLeave(t *testing.T) {
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	b.s.Node.Dir = b.dir
	a.s.Node.Dir = a.dir
	fa, fb := withFeed(t, a), withFeed(t, b)
	_ = fa.Put("project", "p1/name", "web")
	_ = fb.Put("project", "old/name", "from another workspace")
	code, _, _ := a.s.Node.Invite()
	if _, err := b.s.Node.Join(context.Background(), a.addr, code); err != nil {
		t.Fatal(err)
	}
	if l, _ := fb.List("project"); len(l) != 0 {
		t.Fatalf("attic kept its feed across a join: %v", l)
	}
	_ = fb.Put("project", "p2/name", "docs")

	// studio removes attic: attic is told, and starts empty; studio keeps its own.
	if told, err := a.s.Node.Remove(context.Background(), "attic"); err != nil || !told {
		t.Fatalf("remove: told %v, %v", told, err)
	}
	if l, _ := fb.List("project"); len(l) != 0 {
		t.Fatalf("attic kept its feed after being removed: %v", l)
	}
	if l, _ := fa.List("project"); len(l) != 1 {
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
	if l, _ := fa.List("project"); len(l) != 1 {
		t.Fatalf("studio's feed after attic left: %v", l)
	}
}
