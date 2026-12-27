package records_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// Adopt seals only this machine's own entries kept with no seal: an entry
// attic made (Stamp attic, sealed by attic) that studio removed is left as
// it is, attic's seal kept, nothing adopted.
func TestAdoptLeavesAnotherMachinesEntry(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })
	fake := &replica.Seal{Key: make([]byte, replica.SealKey), Bind: []byte{1}, Sig: make([]byte, replica.SealSig)}
	e := replica.Entry{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p9/folders", Elem: "attic:/work/shop",
		Stamp: clock.Timestamp{Wall: start.UnixMilli() - 50, Node: "attic"}, Seal: fake,
		Deleted: true, Removed: clock.Timestamp{Wall: start.UnixMilli() - 40, Node: "studio"}}
	if _, err := f.Apply("attic", feed.Batch{Epoch: "e1", Upto: 1, Entries: []replica.Entry{e}}); err != nil {
		t.Fatal(err)
	}
	must(t, f.UseSeals(testSealer("studio"), nil))
	bare := e
	bare.Seal = nil
	n, err := f.Adopt([]replica.Entry{bare})
	must(t, err)
	if n != 0 {
		t.Errorf("adopted %d of another machine's entries", n)
	}
	b, err := f.Next("garage")
	must(t, err)
	for _, x := range b.Entries {
		if x.Key == "p9/folders" && x.Seal == nil {
			t.Errorf("Adopt (n=%d) wiped attic's seal on attic's entry: %+v", n, x)
		}
	}
}

// UseSeals never adopts a removed add, even on a key any machine may write
// (a project's tags, link pairs): sealing its removal could take a tag or
// link out on machines that still show it. It goes to the hooks, which
// leave it alone unless it is a folder of this machine's own.
func TestUseSealsLeavesRemovedTagsUnsealed(t *testing.T) {
	now := func() time.Time { return start }
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	must(t, err)
	f, err := feed.New(db, clock.New("studio", now), now)
	must(t, err)
	t.Cleanup(func() { _ = f.Close() })
	e := replica.Entry{Kind: replica.SetAdd, Collection: records.CollProjects, Key: "p9/tags", Elem: "made-up",
		Stamp:   clock.Timestamp{Wall: start.UnixMilli() - 50, Node: "studio"},
		Deleted: true, Removed: clock.Timestamp{Wall: start.UnixMilli() - 40, Node: "studio"}}
	if _, err := f.Apply("evil", feed.Batch{Epoch: "e1", Upto: 1, Entries: []replica.Entry{e}}); err != nil {
		t.Fatal(err)
	}
	must(t, f.UseSeals(testSealer("studio"), nil))
	b, err := f.Next("garage")
	must(t, err)
	for _, x := range b.Entries {
		if x.Key == "p9/tags" && (x.Seal != nil || x.RmSeal != nil) {
			t.Errorf("a removed tag forged in studio's name was sealed at UseSeals: %+v", x)
		}
	}
}
