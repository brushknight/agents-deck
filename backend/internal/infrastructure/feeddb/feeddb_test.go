package feeddb_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// wall is a machine's wall clock, stepped by the test.
type wall struct {
	mu sync.Mutex
	t  time.Time
}

func (w *wall) now() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.t }
func (w *wall) step(d time.Duration) {
	w.mu.Lock()
	w.t = w.t.Add(d)
	w.mu.Unlock()
}

// machine is one deck's feed: its file, clock and service.
type machine struct {
	name string
	path string
	w    *wall
	hlc  *clock.HLC
	f    *feed.Service
}

var start = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

func newMachine(t *testing.T, name string) *machine {
	t.Helper()
	m := &machine{name: name, path: filepath.Join(t.TempDir(), feeddb.File), w: &wall{t: start}}
	m.open(t)
	return m
}

// open (again) the machine's feed, on a fresh clock: as after a restart
// with no clock.json.
func (m *machine) open(t *testing.T) {
	t.Helper()
	db, err := feeddb.Open(m.path)
	if err != nil {
		t.Fatal(err)
	}
	m.hlc = clock.New(m.name, m.w.now)
	f, err := feed.New(db, m.hlc, m.w.now)
	if err != nil {
		t.Fatal(err)
	}
	m.f = f
	t.Cleanup(func() { _ = f.Close() })
}

// send pushes from's feed to to until to has it all, as the link does
// (node/feed.go): Next, Apply on the other side, Ack with its answer.
func send(t *testing.T, from, to *machine) {
	t.Helper()
	for range 100 {
		b, err := from.f.Next(to.name)
		if err != nil {
			t.Fatal(err)
		}
		have, err := to.f.Apply(from.name, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := from.f.Ack(to.name, b.Epoch, have); err != nil {
			t.Fatal(err)
		}
		if b.Upto == b.From && have == b.Upto {
			return
		}
	}
	t.Fatalf("%s to %s: no end", from.name, to.name)
}

func both(t *testing.T, a, b *machine) { send(t, a, b); send(t, b, a) }

func list(t *testing.T, m *machine, coll string) map[string]string {
	t.Helper()
	l, err := m.f.List(coll)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range l {
		out[k] = string(v)
	}
	return out
}

func members(t *testing.T, m *machine, coll, key string) []string {
	t.Helper()
	got, err := m.f.Members(coll, key)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Both machines rename the same project while apart, and each writes
// keys of its own: after one exchange each way they hold the same, and
// the later rename won on both.
func TestConcurrentWritesConvergeOnBothSides(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "web"))
	b.w.step(2 * time.Second) // attic renames a little later
	must(t, b.f.Put("project", "p1/name", "site"))
	must(t, a.f.Put("project", "p1/colour", "teal"))
	must(t, b.f.Put("project", "p2/name", "docs"))
	must(t, b.f.Delete("project", "p3/name")) // a delete of something never written is a tombstone too

	both(t, a, b)
	want := map[string]string{"p1/name": `"site"`, "p1/colour": `"teal"`, "p2/name": `"docs"`}
	for _, m := range []*machine{a, b} {
		if got := list(t, m, "project"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %v, want %v", m.name, got, want)
		}
	}
	var name string
	if ok, err := a.f.Get("project", "p1/name", &name); !ok || err != nil || name != "site" {
		t.Fatalf("Get: %q %v %v", name, ok, err)
	}
	// Once more changes nothing: merging is idempotent.
	seqA, _ := a.f.Seq()
	both(t, a, b)
	if s, _ := a.f.Seq(); s != seqA {
		t.Fatalf("a second exchange changed studio's copy: seq %d to %d", seqA, s)
	}
}

// The same moment on both: the machine name breaks the tie, the same way on both.
func TestSameMomentTieBreaksTheSameWay(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("setting", "onAway", "ask"))
	must(t, b.f.Put("setting", "onAway", "nothing"))
	both(t, a, b)
	for _, m := range []*machine{a, b} {
		if got := list(t, m, "setting")["onAway"]; got != `"ask"` {
			t.Fatalf("%s: %s, want studio's (studio > attic)", m.name, got)
		}
	}
}

// A folder added on one machine while the other removes it (having seen
// only the earlier add) stays: add wins. A remove that saw every add takes
// it out everywhere.
func TestAddWinsOverRemove(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Add("project", "p1/folders", "studio:/src/web"))
	must(t, a.f.Add("project", "p1/folders", "attic:/srv/web"))
	both(t, a, b)

	must(t, b.f.Remove("project", "p1/folders", "studio:/src/web")) // attic removes it...
	must(t, a.f.Add("project", "p1/folders", "studio:/src/web"))    // ...while studio adds it again
	must(t, b.f.Remove("project", "p1/folders", "attic:/srv/web"))  // and nobody adds this one again
	both(t, a, b)
	for _, m := range []*machine{a, b} {
		if got := members(t, m, "project", "p1/folders"); !reflect.DeepEqual(got, []string{"studio:/src/web"}) {
			t.Fatalf("%s: %v, want the concurrent add kept and the other removed", m.name, got)
		}
	}

	must(t, b.f.Remove("project", "p1/folders", "studio:/src/web")) // now it has seen both adds
	both(t, a, b)
	for _, m := range []*machine{a, b} {
		if got := members(t, m, "project", "p1/folders"); len(got) != 0 {
			t.Fatalf("%s: %v after a remove that saw every add", m.name, got)
		}
	}
	// Removing what isn't there is no change.
	seq, _ := b.f.Seq()
	must(t, b.f.Remove("project", "p1/folders", "nowhere"))
	if s, _ := b.f.Seq(); s != seq {
		t.Fatal("removing an element not in the set wrote something")
	}
}

// A tombstone goes only once every member has confirmed it, and is old
// enough; an older write arriving after it doesn't bring the key back.
func TestTombstoneGCOnlyAfterAllMembersSawIt(t *testing.T) {
	a, b, c := newMachine(t, "studio"), newMachine(t, "attic"), newMachine(t, "laptop")
	must(t, a.f.Put("link", "x", true))
	send(t, a, b)
	send(t, a, c)
	must(t, a.f.Delete("link", "x"))
	a.w.step(31 * 24 * time.Hour)
	members := []string{"attic", "laptop"}

	if n, err := a.f.Collect(members); err != nil || n != 0 {
		t.Fatalf("collected %d (%v) before anyone saw the tombstone", n, err)
	}
	send(t, a, b)
	if n, _ := a.f.Collect(members); n != 0 {
		t.Fatalf("collected %d with laptop not having seen it", n)
	}
	// laptop's old live copy reaching attic doesn't bring the key back.
	send(t, c, b)
	if got := list(t, b, "link"); len(got) != 0 {
		t.Fatalf("attic: %v: an older write came back over the tombstone", got)
	}
	send(t, a, c)
	if n, _ := a.f.Collect(members); n != 1 {
		t.Fatalf("collected %d once every member had it, want 1", n)
	}
	if got := list(t, a, "link"); len(got) != 0 {
		t.Fatalf("studio: %v after collecting", got)
	}
	// The numbers go on from where they were: nothing is sent again.
	b0, _ := a.f.Next("attic")
	if len(b0.Entries) != 0 || b0.Upto != b0.From {
		t.Fatalf("after collecting, attic is sent %+v", b0)
	}
}

func TestTombstoneKeptUntilOldEnough(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Delete("link", "x"))
	send(t, a, b)
	a.w.step(29 * 24 * time.Hour)
	if n, _ := a.f.Collect([]string{"attic"}); n != 0 {
		t.Fatalf("collected %d at 29 days", n)
	}
	a.w.step(2 * 24 * time.Hour)
	if n, _ := a.f.Collect([]string{"attic"}); n != 1 {
		t.Fatalf("collected %d at 31 days, want 1", n)
	}
	// A machine that left no longer holds tombstones back.
	must(t, a.f.Delete("link", "y"))
	a.w.step(31 * 24 * time.Hour)
	b.w.step(62 * 24 * time.Hour) // attic's clock keeps up with studio's
	if n, _ := a.f.Collect([]string{"attic", "laptop"}); n != 0 {
		t.Fatalf("collected %d with laptop never having confirmed", n)
	}
	send(t, a, b)
	must(t, a.f.Forget("laptop"))
	if n, _ := a.f.Collect([]string{"attic"}); n != 1 {
		t.Fatalf("collected %d once laptop left, want 1", n)
	}
}

// Three machines; studio and laptop can't reach each other. Each writes;
// attic passes on what it took in, so all three converge; when the link
// between studio and laptop comes back, nothing changes.
func TestPartitionThenHeal(t *testing.T) {
	a, b, c := newMachine(t, "studio"), newMachine(t, "attic"), newMachine(t, "laptop")
	must(t, a.f.Put("project", "p1/name", "web"))
	both(t, a, b)
	both(t, b, c)

	// Cut studio from laptop; both rename p1, laptop later.
	must(t, a.f.Put("project", "p1/name", "from studio"))
	c.w.step(time.Second)
	must(t, c.f.Put("project", "p1/name", "from laptop"))
	must(t, a.f.Add("tags", "p1", "ios"))
	must(t, c.f.Add("tags", "p1", "web"))
	both(t, a, b)
	both(t, b, c)
	both(t, a, b)
	want := map[string]string{"p1/name": `"from laptop"`}
	for _, m := range []*machine{a, b, c} {
		if got := list(t, m, "project"); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %v, want %v", m.name, got, want)
		}
		if got := members(t, m, "tags", "p1"); len(got) != 2 {
			t.Fatalf("%s: tags %v, want both", m.name, got)
		}
	}
	// Healed: the direct exchange brings nothing new.
	seqs := []int64{}
	for _, m := range []*machine{a, c} {
		s, _ := m.f.Seq()
		seqs = append(seqs, s)
	}
	both(t, a, c)
	for i, m := range []*machine{a, c} {
		if s, _ := m.f.Seq(); s != seqs[i] {
			t.Fatalf("%s changed when the partition healed: seq %d to %d", m.name, seqs[i], s)
		}
	}
}

// A restart keeps the entries, the epoch and the numbers; the clock
// starts after the latest entry kept even when the wall clock stepped back
// an hour and clock.json is gone, so a write after the restart still wins.
func TestRestartKeepsDataAndNeverMovesTheClockBack(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "before"))
	must(t, a.f.Add("tags", "p1", "ios"))
	latest := a.hlc.Now()
	must(t, a.f.Put("project", "p9/name", "last")) // the latest entry kept: after latest
	send(t, a, b)
	epoch := a.f.Epoch()
	seq, _ := a.f.Seq()
	must(t, a.f.Close())

	a.w.step(-time.Hour)
	a.open(t)
	if a.f.Epoch() != epoch {
		t.Fatalf("epoch %s after a restart, was %s", a.f.Epoch(), epoch)
	}
	if s, _ := a.f.Seq(); s != seq {
		t.Fatalf("seq %d after a restart, was %d", s, seq)
	}
	if got := list(t, a, "project"); got["p1/name"] != `"before"` {
		t.Fatalf("after a restart: %v", got)
	}
	if got := members(t, a, "tags", "p1"); len(got) != 1 {
		t.Fatalf("tags after a restart: %v", got)
	}
	if now := a.hlc.Now(); !latest.Before(now) {
		t.Fatalf("the clock went back across the restart: %v then %v", latest, now)
	}
	must(t, a.f.Put("project", "p1/name", "after"))
	if got := list(t, a, "project"); got["p1/name"] != `"after"` {
		t.Fatalf("a write after the restart lost: %v", got)
	}
	// attic's confirmation was kept: only the new write goes.
	nb, _ := a.f.Next("attic")
	if len(nb.Entries) != 1 {
		t.Fatalf("after a restart attic is sent %d entries, want only the new one", len(nb.Entries))
	}
}

// attic loses its copy (a new feed.db): studio's next batch doesn't start
// where attic is, attic says so, and studio sends everything again.
func TestLostCopyIsSentAgain(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "web"))
	must(t, a.f.Put("project", "p2/name", "docs"))
	send(t, a, b)
	must(t, b.f.Close())
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(b.path + suffix)
	}
	b.open(t)
	send(t, a, b) // nothing new here: the check alone finds the gap
	if got := list(t, b, "project"); len(got) != 2 {
		t.Fatalf("attic after losing its copy: %v", got)
	}
}

// A batch with timestamps more than clock.MaxAhead ahead is refused whole,
// and doesn't move this machine's clock; nor does a batch with a bad entry.
func TestBatchesRefused(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	a.w.step(10 * time.Minute) // studio's clock is 10 minutes ahead
	must(t, a.f.Put("project", "p1/name", "web"))
	batch, _ := a.f.Next("attic")
	if _, err := b.f.Apply("studio", batch); !errors.Is(err, feed.ErrClockAhead) {
		t.Fatalf("a batch 10 minutes ahead: %v, want ErrClockAhead", err)
	}
	if got := list(t, b, "project"); len(got) != 0 {
		t.Fatalf("refused, yet kept: %v", got)
	}
	if now := b.hlc.Now(); now.Time().After(start.Add(clock.MaxAhead)) {
		t.Fatalf("attic's clock followed: %v", now)
	}

	bad := feed.Batch{Epoch: "e", Upto: 2, Entries: []replica.Entry{
		{Kind: replica.Register, Collection: "project", Key: "ok", Stamp: clock.Timestamp{Wall: start.UnixMilli(), Node: "studio"}, Value: []byte(`1`)},
		{Kind: "counter", Collection: "project", Key: "k", Stamp: clock.Timestamp{Wall: start.UnixMilli(), Node: "studio"}},
	}}
	if _, err := b.f.Apply("studio", bad); !errors.Is(err, feed.ErrBadBatch) {
		t.Fatalf("a batch with an unknown kind: %v, want ErrBadBatch", err)
	}
	if got := list(t, b, "project"); len(got) != 0 {
		t.Fatalf("a refused batch was partly kept: %v", got)
	}
}

// Large feeds go in batches of feed.BatchMax, each confirmed.
func TestLargeFeedGoesInBatches(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	n := feed.BatchMax*2 + 7
	for i := range n {
		must(t, a.f.Put("map", "tile/"+strconv.Itoa(i), i))
	}
	first, _ := a.f.Next("attic")
	if len(first.Entries) != feed.BatchMax {
		t.Fatalf("first batch: %d entries", len(first.Entries))
	}
	send(t, a, b)
	if got := list(t, b, "map"); len(got) != n {
		t.Fatalf("attic has %d of %d", len(got), n)
	}
}

func TestFileIsPrivate(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("setting", "k", 1))
	fi, err := os.Stat(a.path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("feed.db is %v, want 0600", fi.Mode().Perm())
	}
}

func TestOnChangeTellsCollections(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	var got [][]string
	b.f.OnChange(func(c []string) { got = append(got, c) })
	must(t, a.f.Put("project", "p1/name", "web"))
	must(t, a.f.Add("link", "a1", "a2"))
	send(t, a, b)
	if len(got) != 1 || !reflect.DeepEqual(got[0], []string{"project", "link"}) {
		t.Fatalf("OnChange: %v", got)
	}
	send(t, a, b)
	if len(got) != 1 {
		t.Fatalf("OnChange told for a batch that changed nothing: %v", got)
	}
}

// Do keeps several changes at once, in order, and tells every listener
// once; a remove in it marks what was kept before.
func TestDoKeepsChangesTogether(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	var told1, told2 int
	a.f.OnChange(func([]string) { told1++ })
	a.f.OnChange(func([]string) { told2++ })
	must(t, a.f.Add("project", "p1/folders", "studio:/old"))
	must(t, a.f.Do(
		feed.PutOp("project", "p1/name", "shop"),
		feed.RemoveOp("project", "p1/folders", "studio:/old"),
		feed.AddOp("project", "p1/folders", "studio:/b"),
		feed.AddOp("project", "p1/folders", "studio:/a"),
		feed.RemoveOp("project", "p1/folders", "studio:/none"),
		feed.DeleteOp("project", "p1/tool"),
	))
	if told1 != 2 || told2 != 2 {
		t.Fatalf("listeners told %d and %d times, want 2 each", told1, told2)
	}
	if got := members(t, a, "project", "p1/folders"); !reflect.DeepEqual(got, []string{"studio:/b", "studio:/a"}) {
		t.Fatalf("folders: %v, want in the order added", got)
	}
	send(t, a, b)
	if got := list(t, b, "project"); got["p1/name"] != `"shop"` {
		t.Fatalf("on attic: %v", got)
	}
	if err := a.f.Do(feed.Op{}); err == nil {
		t.Fatal("an empty Op passed")
	}
}

// Reset empties the feed: entries, what is known of other machines and the
// collected horizon go, and the copy has a new epoch.
func TestResetStartsEmpty(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "web"))
	must(t, a.f.Add("tags", "p1", "ios"))
	send(t, a, b)
	send(t, b, a)
	var told [][]string
	b.f.OnChange(func(c []string) { told = append(told, c) })
	var why []feed.ResetReason
	b.f.OnReset(func(r feed.ResetReason) { why = append(why, r) })
	b.f.OnReset(func(r feed.ResetReason) { why = append(why, "second:"+r) })
	epoch := b.f.Epoch()
	must(t, b.f.Reset(feed.ResetLeft))
	if !reflect.DeepEqual(why, []feed.ResetReason{feed.ResetLeft, "second:" + feed.ResetLeft}) {
		t.Fatalf("OnReset hooks told %v, want left to each, in order", why)
	}
	if b.f.Epoch() == epoch {
		t.Fatal("same epoch after Reset")
	}
	if got := list(t, b, "project"); len(got) != 0 {
		t.Fatalf("after Reset: %v", got)
	}
	if len(told) != 1 || told[0] != nil {
		t.Fatalf("OnChange after Reset: %v, want once with no collections", told)
	}
	// studio notices from attic's next batch and sends everything again.
	send(t, b, a)
	send(t, a, b)
	if got := list(t, b, "project"); got["p1/name"] != `"web"` {
		t.Fatalf("attic after Reset and an exchange: %v", got)
	}
}

// A forgotten machine's copy is never taken in again.
func TestForgottenCopyRefused(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, b.f.Put("project", "p1/name", "web"))
	send(t, b, a)
	must(t, a.f.Forget("attic"))
	must(t, b.f.Put("project", "p2/name", "docs"))
	batch, _ := b.f.Next("studio")
	if _, err := a.f.Apply("attic", batch); !errors.Is(err, feed.ErrRetired) {
		t.Fatalf("a batch from a forgotten copy: %v, want ErrRetired", err)
	}
	// Reset (as on joining again), it is taken in.
	must(t, b.f.Reset(feed.ResetStale))
	must(t, b.f.Put("project", "p3/name", "site"))
	send(t, b, a)
	if got := list(t, a, "project"); got["p3/name"] != `"site"` {
		t.Fatalf("a fresh copy after Reset: %v", got)
	}
}

// Batches over BatchMax entries, or ending before they start, are refused.
func TestMalformedBatchesRefused(t *testing.T) {
	a := newMachine(t, "studio")
	e := replica.Entry{Kind: replica.Register, Collection: "c", Key: "k", Stamp: clock.Timestamp{Wall: start.UnixMilli(), Node: "attic"}, Value: []byte(`1`)}
	big := feed.Batch{Epoch: "e", Upto: feed.BatchMax + 1}
	for range feed.BatchMax + 1 {
		big.Entries = append(big.Entries, e)
	}
	if _, err := a.f.Apply("attic", big); !errors.Is(err, feed.ErrBadBatch) {
		t.Fatalf("%d entries: %v, want ErrBadBatch", len(big.Entries), err)
	}
	if _, err := a.f.Apply("attic", feed.Batch{Epoch: "e", From: 5, Upto: 4}); !errors.Is(err, feed.ErrBadBatch) {
		t.Fatalf("up to 4 from 5: %v, want ErrBadBatch", err)
	}
}

// A path with "?", "#", "%" and a space opens the file at that path.
func TestPathIsEscaped(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a ?b#c%20d")
	path := filepath.Join(dir, feeddb.File)
	db, err := feeddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	must(t, db.SetAcked("attic", 1))
	must(t, db.Close())
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("not at the path asked for: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 {
		t.Fatalf("files beside the folder: %v", entries)
	}
}

// A batch from a machine saying it has less of this copy than was
// confirmed is a batch still on its way, not a lost copy: nothing is sent
// again. Only less than it said before lowers what it confirmed.
func TestNoResendForABatchOnItsWay(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "web"))
	send(t, a, b)
	must(t, b.f.Put("project", "p2/name", "docs"))
	early, _ := b.f.Next("studio") // says it has 1 of studio's copy
	must(t, a.f.Put("project", "p3/name", "site"))
	send(t, a, b) // studio's acked for attic: 2
	if _, err := a.f.Apply("attic", early); err != nil {
		t.Fatal(err)
	}
	if nb, _ := a.f.Next("attic"); nb.From != 2 {
		t.Fatalf("a batch on its way lowered what attic confirmed to %d", nb.From)
	}
	later, _ := b.f.Next("studio") // says 2
	if _, err := a.f.Apply("attic", later); err != nil {
		t.Fatal(err)
	}
	gone := later
	gone.Have = 0 // attic's copy went back: it has less than it said
	gone.From = gone.Upto
	if _, err := a.f.Apply("attic", gone); err != nil {
		t.Fatal(err)
	}
	if nb, _ := a.f.Next("attic"); nb.From != 0 {
		t.Fatalf("less than attic said before didn't start it over: from %d", nb.From)
	}
}

// A reader racing a Reset never sees the feed empty: an OnBeforeReset hook
// takes the value, an OnReset hook writes it back, and readers wait across
// both. The hooks are told why, before and after.
func TestReaderNeverSeesTheFeedEmptyAcrossAReset(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("project", "p1/name", "web"))
	var carried map[string]string
	var order []string
	a.f.OnBeforeReset(func(why feed.ResetReason) {
		order = append(order, "before:"+string(why))
		carried = list(t, a, "project") // reads, writes waiting
	})
	a.f.OnReset(func(why feed.ResetReason) {
		order = append(order, "after:"+string(why))
		for k, v := range carried {
			var x any
			_ = json.Unmarshal([]byte(v), &x)
			must(t, a.f.Put("project", k, x))
		}
	})
	stop := make(chan struct{})
	empty := make(chan int, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		n := 0
		for {
			select {
			case <-stop:
				empty <- n
				return
			default:
			}
			if l, err := a.f.List("project"); err == nil && len(l) == 0 {
				n++
			}
			var name string
			if ok, err := a.f.Get("project", "p1/name", &name); err == nil && !ok {
				n++
			}
		}
	}()
	for range 20 {
		must(t, a.f.Reset(feed.ResetLeft))
	}
	close(stop)
	<-done
	if n := <-empty; n != 0 {
		t.Fatalf("a reader saw the feed empty %d times during a Reset", n)
	}
	if len(order) != 40 || order[0] != "before:left" || order[1] != "after:left" {
		t.Fatalf("hooks: %v, want before then after, each Reset", order[:min(4, len(order))])
	}
	if got := list(t, a, "project"); got["p1/name"] != `"web"` {
		t.Fatalf("after the Resets: %v", got)
	}
}
