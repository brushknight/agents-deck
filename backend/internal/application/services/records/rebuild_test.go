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

// The first time studio seals, the records kept in its name from before
// are written again sealed only where studio can tell they are its own: a
// folder that is on this computer, a tile its positions.json has at the
// same place. A folder or tile another machine forged in its name stays
// unsealed.
func TestRebuildOwnWritesAgainOnlyWhatIsOwn(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })

	real := t.TempDir()
	here := agentmap.Spot{X: 10, Y: 20, Hand: true}
	at := func(ms int64) clock.Timestamp { return clock.Timestamp{Wall: start.UnixMilli() - ms, Node: "studio"} }
	legacy := []replica.Entry{
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:" + real, Stamp: at(50)},
		{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p1/folders", Elem: "studio:/no/such/folder", Stamp: at(40)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/k3f9a2@studio", Value: []byte(`{"x":10,"y":20,"hand":true}`), Stamp: at(30)},
		{Kind: replica.Register, Collection: records.CollMap, Key: "spot/zz9@studio", Value: []byte(`{"x":1,"y":2,"hand":true}`), Stamp: at(20)},
	}
	// Taken in from another machine before seals were checked: no origin here.
	if _, err := f.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: legacy}); err != nil {
		t.Fatal(err)
	}
	f.OnFirstSeal(records.RebuildOwn(f, "studio", func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && st.IsDir()
	}, map[string]agentmap.Spot{"k3f9a2": here, "zz9": {X: 5}}))
	must(t, f.UseSeals(testSealer("studio"), nil))

	adds, err := f.MembersBy(records.CollProjects, "p1/folders")
	must(t, err)
	if len(adds) != 2 {
		t.Fatalf("folders: %+v", adds)
	}
	st, err := f.ListStamped(records.CollMap)
	must(t, err)
	if s := st["spot/k3f9a2@studio"]; s.Stamp.Wall <= at(30).Wall {
		t.Errorf("studio's own tile wasn't written again: %+v", s)
	}
	if s := st["spot/zz9@studio"]; s.Stamp != at(20) {
		t.Errorf("a tile positions.json doesn't have there was written again: %+v", s)
	}

	// What goes to another machine: only what was written again is sealed.
	b, err := f.Next("attic")
	must(t, err)
	sealed := map[string]bool{}
	for _, e := range b.Entries {
		if e.Seal != nil {
			sealed[e.Key+" "+e.Elem] = true
		}
	}
	want := map[string]bool{"p1/folders studio:" + real: true, "spot/k3f9a2@studio ": true}
	for k := range sealed {
		if !want[k] {
			t.Errorf("sealed though not studio's own for sure: %s", k)
		}
	}
	for k := range want {
		if !sealed[k] {
			t.Errorf("not written again sealed: %s", k)
		}
	}
	// Once only.
	must(t, f.UseSeals(testSealer("studio"), nil))
}
