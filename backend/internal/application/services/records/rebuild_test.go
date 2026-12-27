package records_test

import (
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

// A write of RebuildOwn that fails is tried again, so this machine's own
// records don't stay unsealed (left out everywhere) until the next start.
func TestRebuildOwnTriesAgain(t *testing.T) {
	old, oldTries := records.RebuildRetry, records.RebuildTries
	records.RebuildRetry, records.RebuildTries = 10*time.Millisecond, 4
	t.Cleanup(func() { records.RebuildRetry, records.RebuildTries = old, oldTries })
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	inner, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = inner.Close() })
	f := &flakyFeed{Feed: inner, fails: 2}
	here := agentmap.Spot{X: 10, Y: 20, Hand: true}
	legacy := []replica.Entry{{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio",
		Value: []byte(`{"x":10,"y":20,"hand":true}`), Stamp: clock.Timestamp{Wall: start.UnixMilli() - 30, Node: "studio"}}}
	records.RebuildOwn(f, "studio", records.OwnFolders{}, map[string]agentmap.Spot{"k3f9a2": here})(legacy)
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		f.mu.Lock()
		n := f.tries
		f.mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var s agentmap.Spot
	if ok, err := inner.Get(records.CollMap, "spot/k3f9a2@studio", &s); err != nil || !ok || s != here {
		t.Fatalf("not written after the retries: %v %v %+v (%d tries)", ok, err, s, f.tries)
	}
	// One that keeps failing stops after RebuildTries.
	g := &flakyFeed{Feed: inner, fails: 100}
	records.RebuildOwn(g, "studio", records.OwnFolders{}, map[string]agentmap.Spot{"k3f9a2": here})(legacy)
	time.Sleep(300 * time.Millisecond)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tries != records.RebuildTries {
		t.Errorf("%d tries, want %d", g.tries, records.RebuildTries)
	}
}
