package records_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// When studio seals, the folders and tiles kept in its name from before
// are written again sealed only where studio can tell they are its own: a
// folder on this computer, under its home folder or in its projects.json
// (never "/"), a tile its positions.json has at the same place. A folder
// or tile another machine forged in its name stays unsealed. Anything
// else in its name (a project's name) is sealed as it is. A second start
// writes nothing again.
func TestRebuildOwnWritesAgainOnlyWhatIsOwn(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })

	home := t.TempDir()
	real := filepath.Join(home, "shop")
	must(t, os.Mkdir(real, 0o700))
	outside := t.TempDir() // a folder, but not under home
	listed := t.TempDir()  // not under home, but in projects.json
	here := agentmap.Spot{X: 10, Y: 20, Hand: true}
	at := func(ms int64) clock.Timestamp { return clock.Timestamp{Wall: start.UnixMilli() - ms, Node: "studio"} }
	legacy := []replica.Entry{
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + real, Stamp: at(50)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:/no/such/folder", Stamp: at(40)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:/", Stamp: at(39)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + home, Stamp: at(39)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + outside, Stamp: at(38)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + listed, Stamp: at(37)},
		{Kind: replica.Register, Collection: records.CollProjects, Key: "p1/name", Value: []byte(`"web"`), Stamp: at(35)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio", Value: []byte(`{"x":10,"y":20,"hand":true}`), Stamp: at(30)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/zz9@studio", Value: []byte(`{"x":1,"y":2,"hand":true}`), Stamp: at(20)},
	}
	// Taken in from another machine before seals were checked: no origin here.
	if _, err := f.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	f.OnLegacy(hook(records.RebuildOwn(f, "studio", records.OwnFolders{
		IsDir: func(p string) bool {
			st, err := os.Stat(p)
			return err == nil && st.IsDir()
		},
		Home:   home,
		Listed: map[string]bool{listed: true, home: true}, // the home folder, even listed: never
	}, map[string]agentmap.Spot{"k3f9a2": here, "zz9": {X: 5}})))
	must(t, f.UseSeals(testSealer("studio"), nil))

	st, err := f.ListStamped(records.CollMap)
	must(t, err)
	if s := st["spot/k3f9a2@studio"]; s.Stamp.Wall <= at(30).Wall {
		t.Errorf("studio's own tile wasn't written again: %+v", s)
	}
	if s := st["spot/zz9@studio"]; s.Stamp != at(20) {
		t.Errorf("a tile positions.json doesn't have there was written again: %+v", s)
	}

	// What goes to another machine: only what was written again, or means
	// the same whoever wrote it, is sealed.
	sent := func() map[string]bool {
		b, err := f.Next("attic")
		must(t, err)
		sealed := map[string]bool{}
		for _, e := range b.Entries {
			if e.Seal != nil {
				sealed[e.Key+" "+e.Elem] = true
			}
		}
		return sealed
	}
	sealed := sent()
	want := map[string]bool{"p1/folders studio:" + real: true, "p1/folders studio:" + listed: true,
		"spot/k3f9a2@studio ": true, "p1/name ": true}
	for k := range sealed {
		if !want[k] {
			t.Errorf("sealed though not studio's own for sure: %s", k)
		}
	}
	for k := range want {
		if !sealed[k] {
			t.Errorf("not sealed: %s", k)
		}
	}
	st, err = f.ListStamped(records.CollProjects)
	must(t, err)
	if s := st["p1/name"]; s.Stamp != at(35) {
		t.Errorf("a project's name was written again instead of sealed as it was: %+v", s)
	}

	// The next start: nothing is added twice.
	adds := func() int {
		n := 0
		b, err := f.Next("garage")
		must(t, err)
		for _, e := range b.Entries {
			if e.Kind == replica.SetAdd {
				n++
			}
		}
		return n
	}
	before := adds()
	must(t, f.UseSeals(testSealer("studio"), nil))
	if after := adds(); after != before {
		t.Errorf("a second start added folders again: %d adds, then %d", before, after)
	}
}

// A tile studio deleted before seals (a tombstone in its name) is deleted
// again, sealed, so the other machines stop dropping it, but only while
// positions.json has no spot for the agent. A folder that was removed is
// never added back.
func TestRebuildOwnResealsOwnTombstones(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })
	home := t.TempDir()
	real := filepath.Join(home, "shop")
	must(t, os.Mkdir(real, 0o700))
	at := func(ms int64) clock.Timestamp { return clock.Timestamp{Wall: start.UnixMilli() - ms, Node: "studio"} }
	legacy := []replica.Entry{
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/wjxapc@studio", Deleted: true, Stamp: at(30)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio", Deleted: true, Stamp: at(29)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/zz9@attic", Deleted: true, Stamp: at(28)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + real, Stamp: at(27),
			Deleted: true, Removed: at(26)},
	}
	if _, err := f.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	f.OnLegacy(hook(records.RebuildOwn(f, "studio", records.OwnFolders{
		IsDir: func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() },
		Home:  home,
	}, map[string]agentmap.Spot{"k3f9a2": {X: 1}}))) // k3f9a2 has a spot here again
	must(t, f.UseSeals(testSealer("studio"), nil))

	b, err := f.Next("attic")
	must(t, err)
	sealed := map[string]replica.Entry{}
	for _, e := range b.Entries {
		if e.Seal != nil {
			sealed[e.Key+" "+e.Elem] = e
		}
	}
	if e, ok := sealed["spot/wjxapc@studio "]; !ok || !e.Deleted || e.Stamp.Wall <= at(30).Wall {
		t.Errorf("studio's own tombstone wasn't deleted again, sealed: %+v (%v)", e, ok)
	}
	if _, ok := sealed["spot/k3f9a2@studio "]; ok {
		t.Error("a tombstone for an agent with a spot here was written again")
	}
	if _, ok := sealed["spot/zz9@attic "]; ok {
		t.Error("another machine's tombstone was written in studio's name")
	}
	if folders, _ := f.Members(records.CollProjects, "p1/folders"); len(folders) != 0 {
		t.Errorf("a removed folder came back: %v", folders)
	}
}

// The tombstone is checked against the feed as it is when the ops are made:
// a tile placed meanwhile is never deleted.
func TestRebuildOwnKeepsATilePlacedSince(t *testing.T) {
	f := &tileFeed{has: true}
	records.RebuildOwn(f, "studio", records.OwnFolders{}, nil)([]replica.Entry{
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/wjxapc@studio", Deleted: true, Stamp: clock.Timestamp{Wall: 1, Node: "studio"}},
	})
	if len(f.ops) != 0 {
		t.Fatalf("deleted a tile placed since: %v", f.ops)
	}
}

// tileFeed is a feed whose map has a tile at every key (has), and that
// keeps the ops it is asked to make.
type tileFeed struct {
	records.Feed
	has bool
	ops []feed.Op
}

func (f *tileFeed) Get(string, string, any) (bool, error) { return f.has, nil }
func (f *tileFeed) Do(ops ...feed.Op) error               { f.ops = append(f.ops, ops...); return nil }

// flakyFeed fails its first writes, as a busy disk would.
type flakyFeed struct {
	records.Feed
	mu    sync.Mutex
	fails int
	tries int
}

func (f *flakyFeed) Do(ops ...feed.Op) error {
	f.mu.Lock()
	f.tries++
	fail := f.tries <= f.fails
	f.mu.Unlock()
	if fail {
		return errors.New("made-up: disk busy")
	}
	return f.Feed.Do(ops...)
}

// hook is a RebuildOwn as an OnLegacy hook, its error dropped.
func hook(rebuild func([]replica.Entry) error) func([]replica.Entry) {
	return func(l []replica.Entry) { _ = rebuild(l) }
}

// sealingFails is a feed where studio's tile k3f9a2 was kept from before
// (unsealed, from evil), and the first write of RebuildOwn at sealing
// fails. rebuild is RebuildOwn over spots (positions.json) as it is when
// called.
func sealingFails(t *testing.T) (inner *feed.Service, f *flakyFeed, spots *map[string]agentmap.Spot, rebuild func([]replica.Entry) error) {
	t.Helper()
	old, oldTries := records.RebuildRetry, records.RebuildTries
	records.RebuildRetry, records.RebuildTries = 10*time.Millisecond, 4
	t.Cleanup(func() { records.RebuildRetry, records.RebuildTries = old, oldTries })
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	inner, err = feed.New(db, clock.New("studio", time.Now), time.Now)
	must(t, err)
	t.Cleanup(func() { _ = inner.Close() })
	legacy := []replica.Entry{{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio",
		Value: []byte(`{"x":10,"y":20,"hand":true}`), Stamp: clock.Timestamp{Wall: time.Now().UnixMilli() - 30, Node: "studio"}}}
	if _, err := inner.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	f = &flakyFeed{Feed: inner, fails: 1}
	spots = &map[string]agentmap.Spot{"k3f9a2": {X: 10, Y: 20, Hand: true}}
	rebuild = func(l []replica.Entry) error { return records.RebuildOwn(f, "studio", records.OwnFolders{}, *spots)(l) }
	failed := false
	inner.OnLegacy(func(l []replica.Entry) { failed = rebuild(l) != nil })
	must(t, inner.UseSeals(testSealer("studio"), nil))
	if !failed {
		t.Fatal("the first write didn't fail")
	}
	return inner, f, spots, rebuild
}

func spotOf(t *testing.T, f *feed.Service) agentmap.Spot {
	t.Helper()
	var s agentmap.Spot
	if _, err := f.Get(records.CollMap, "spot/k3f9a2@studio", &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A write of RebuildOwn that failed is tried again, so this machine's own
// records don't stay unsealed (left out everywhere) until the next start.
func TestRebuildRetryWrites(t *testing.T) {
	inner, f, _, rebuild := sealingFails(t)
	records.RetryRebuild(context.Background(), inner.Legacy, rebuild)
	if l, _ := inner.Legacy(); len(l) != 0 || f.tries != 2 {
		t.Fatalf("still legacy after the retry: %v (%d tries)", l, f.tries)
	}
	if s := spotOf(t, inner); s != (agentmap.Spot{X: 10, Y: 20, Hand: true}) {
		t.Fatalf("written as %+v", s)
	}
}

// The retry starts over from the feed as it is then: a tile moved since
// the failed write isn't put back where it was.
func TestRebuildRetryKeepsAMoveMadeMeanwhile(t *testing.T) {
	inner, f, _, rebuild := sealingFails(t)
	moved := agentmap.Spot{X: 300, Y: 40, Hand: true}
	must(t, inner.Put(records.CollMap, "spot/k3f9a2@studio", moved))
	records.RetryRebuild(context.Background(), inner.Legacy, rebuild)
	if s := spotOf(t, inner); s != moved {
		t.Fatalf("the tile moved to %+v is back at %+v after the retry", moved, s)
	}
	if f.tries != 1 {
		t.Errorf("%d writes: the retry wrote", f.tries)
	}
}

// ... and from positions.json as it is then: a tile it no longer has at
// that place isn't written as this machine's.
func TestRebuildRetryRereadsPositions(t *testing.T) {
	inner, f, spots, rebuild := sealingFails(t)
	*spots = map[string]agentmap.Spot{"k3f9a2": {X: 99, Y: 99, Hand: true}}
	records.RetryRebuild(context.Background(), inner.Legacy, rebuild)
	if l, _ := inner.Legacy(); len(l) != 1 || f.tries != 1 {
		t.Fatalf("legacy %v, %d writes: a spot positions.json no longer has was written", l, f.tries)
	}
}

// One that keeps failing stops after RebuildTries writes; an app that
// stops ends the tries at once.
func TestRebuildRetryStops(t *testing.T) {
	inner, f, _, rebuild := sealingFails(t)
	f.fails = 100
	records.RetryRebuild(context.Background(), inner.Legacy, rebuild)
	if f.tries != records.RebuildTries {
		t.Errorf("%d writes, want %d", f.tries, records.RebuildTries)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := f.tries
	records.RetryRebuild(ctx, inner.Legacy, rebuild)
	if f.tries != n {
		t.Errorf("tried after the app stopped")
	}
}

// The review's proof: RebuildOwn no longer retries on its own, replaying
// the ops it computed at start, so a tile moved after a failed write stays
// where it was moved to.
func TestRetryWritesBackNoStaleTile(t *testing.T) {
	old, oldTries := records.RebuildRetry, records.RebuildTries
	records.RebuildRetry, records.RebuildTries = 200*time.Millisecond, 3
	t.Cleanup(func() { records.RebuildRetry, records.RebuildTries = old, oldTries })
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	inner, err := feed.New(db, clock.New("studio", time.Now), time.Now)
	must(t, err)
	t.Cleanup(func() { _ = inner.Close() })
	f := &flakyFeed{Feed: inner, fails: 1}
	here := agentmap.Spot{X: 10, Y: 20, Hand: true}
	legacy := []replica.Entry{{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio",
		Value: []byte(`{"x":10,"y":20,"hand":true}`), Stamp: clock.Timestamp{Wall: time.Now().UnixMilli() - 30, Node: "studio"}}}
	records.RebuildOwn(f, "studio", records.OwnFolders{}, map[string]agentmap.Spot{"k3f9a2": here})(legacy)
	moved := agentmap.Spot{X: 300, Y: 40, Hand: true}
	must(t, inner.Put(records.CollMap, "spot/k3f9a2@studio", moved)) // the person moves it now
	time.Sleep(600 * time.Millisecond)                               // the retry runs
	var s agentmap.Spot
	if _, err := inner.Get(records.CollMap, "spot/k3f9a2@studio", &s); err != nil {
		t.Fatal(err)
	}
	if s != moved {
		t.Errorf("the tile moved to %+v is back at %+v after the retry", moved, s)
	}
}

// A folder taken out after the failed write stays out after the retry.
func TestRebuildRetryKeepsAFolderTakenOut(t *testing.T) {
	old, oldTries := records.RebuildRetry, records.RebuildTries
	records.RebuildRetry, records.RebuildTries = 10*time.Millisecond, 4
	t.Cleanup(func() { records.RebuildRetry, records.RebuildTries = old, oldTries })
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	inner, err := feed.New(db, clock.New("studio", time.Now), time.Now)
	must(t, err)
	t.Cleanup(func() { _ = inner.Close() })
	home := t.TempDir()
	shop := filepath.Join(home, "shop")
	must(t, os.Mkdir(shop, 0o700))
	elem := "studio:" + shop
	legacy := []replica.Entry{{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: elem,
		Stamp: clock.Timestamp{Wall: time.Now().UnixMilli() - 30, Node: "studio"}}}
	if _, err := inner.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	f := &flakyFeed{Feed: inner, fails: 1}
	folders := records.OwnFolders{Home: home, IsDir: func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }}
	rebuild := func(l []replica.Entry) error { return records.RebuildOwn(f, "studio", folders, nil)(l) }
	failed := false
	inner.OnLegacy(func(l []replica.Entry) { failed = rebuild(l) != nil })
	must(t, inner.UseSeals(testSealer("studio"), nil))
	if !failed {
		t.Fatal("the first write didn't fail")
	}
	must(t, inner.Do(feed.RemoveOp(records.CollProjects, "p1/folders", elem))) // the person takes it out now
	records.RetryRebuild(context.Background(), inner.Legacy, rebuild)
	got, err := inner.Members(records.CollProjects, "p1/folders")
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("the folder taken out is back after the retry: %v", got)
	}
}

// A folder studio removed before seals (a removed add in its name) is
// sealed as it is, stamps kept, so the other machines stop dropping the
// removal on every full resend, even though the folder is gone from this
// computer. A restart after that seals nothing again. A removal another
// machine made, and a folder added again since, are left alone.
func TestRebuildOwnSealsOwnFolderRemovals(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })
	at := func(ms int64, node string) clock.Timestamp {
		return clock.Timestamp{Wall: start.UnixMilli() - ms, Node: node}
	}
	gone := "studio:/no/longer/here"
	legacy := []replica.Entry{
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p352f1528/folders", Elem: gone,
			Stamp: at(50, "studio"), Deleted: true, Removed: at(40, "studio")},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p2/folders", Elem: "studio:/by/attic",
			Stamp: at(39, "studio"), Deleted: true, Removed: at(38, "attic")},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p3/folders", Elem: "studio:/back/again",
			Stamp: at(37, "studio"), Deleted: true, Removed: at(36, "studio")},
	}
	if _, err := f.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	must(t, f.Do(feed.AddOp(records.CollProjects, "p3/folders", "studio:/back/again"))) // added again since
	f.OnLegacy(hook(records.RebuildOwn(f, "studio", records.OwnFolders{}, nil)))
	must(t, f.UseSeals(testSealer("studio"), nil))

	b, err := f.Next("attic")
	must(t, err)
	var removal *replica.Entry
	for _, e := range b.Entries {
		if e.Key == "p352f1528/folders" && e.Elem == gone {
			e := e
			removal = &e
		}
		if e.Key == "p2/folders" && e.RmSeal != nil {
			t.Error("a removal attic made was sealed as studio's")
		}
		if e.Key == "p3/folders" && e.Deleted && e.RmSeal != nil && e.Stamp == at(37, "studio") {
			t.Error("the removal of a folder added again since was sealed")
		}
	}
	if removal == nil || !removal.Deleted || removal.Seal == nil || removal.RmSeal == nil ||
		removal.Stamp != at(50, "studio") || removal.Removed != at(40, "studio") {
		t.Fatalf("studio's own folder removal wasn't sealed as it is: %+v", removal)
	}
	if folders, _ := f.Members(records.CollProjects, "p352f1528/folders"); len(folders) != 0 {
		t.Errorf("the removed folder came back: %v", folders)
	}
	l, err := f.Legacy()
	must(t, err)
	for _, e := range l {
		if e.Key == "p352f1528/folders" {
			t.Errorf("still legacy after it was sealed: %+v", e)
		}
	}
	// A restart: nothing of it is sealed or written again.
	before, err := f.Next("garage")
	must(t, err)
	must(t, f.UseSeals(testSealer("studio"), nil))
	after, err := f.Next("garage")
	must(t, err)
	if len(after.Entries) != len(before.Entries) {
		t.Errorf("the restart wrote again: %d entries, then %d", len(before.Entries), len(after.Entries))
	}
}
