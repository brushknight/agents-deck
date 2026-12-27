package records_test

import (
	"os"
	"path/filepath"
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
	f.OnLegacy(records.RebuildOwn(f, "studio", records.OwnFolders{
		IsDir: func(p string) bool {
			st, err := os.Stat(p)
			return err == nil && st.IsDir()
		},
		Home:   home,
		Listed: map[string]bool{listed: true, home: true}, // the home folder, even listed: never
	}, map[string]agentmap.Spot{"k3f9a2": here, "zz9": {X: 5}}))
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
	f.OnLegacy(records.RebuildOwn(f, "studio", records.OwnFolders{
		IsDir: func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() },
		Home:  home,
	}, map[string]agentmap.Spot{"k3f9a2": {X: 1}})) // k3f9a2 has a spot here again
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
