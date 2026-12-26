package feeddb_test

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

func cp(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			_ = os.Remove(dst)
			return
		}
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	_, _ = io.Copy(out, in)
}

// attic's feed.db goes back to an earlier state (a backup put back) and
// reuses seq numbers studio already confirmed. studio's answer says it has
// more than attic does, attic's copy gets a new epoch, and the write made
// after the rollback still reaches studio.
func TestRolledBackCopyStillDelivers(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, b.f.Put("p", "k1", 1))
	send(t, b, a)
	must(t, b.f.Close())
	for _, s := range []string{"", "-wal", "-shm"} {
		cp(t, b.path+s, b.path+".bak"+s)
	}
	b.open(t)
	must(t, b.f.Put("p", "k2", 2))
	must(t, b.f.Put("p", "k3", 3))
	send(t, b, a)
	must(t, b.f.Close())
	for _, s := range []string{"", "-wal", "-shm"} {
		cp(t, b.path+".bak"+s, b.path+s)
	}
	b.open(t)
	b.w.step(time.Second)
	must(t, b.f.Put("p", "k4", 4))
	send(t, b, a)
	if _, ok := list(t, a, "p")["k4"]; !ok {
		t.Fatalf("studio never got k4, written after attic's copy went back: %v", list(t, a, "p"))
	}
}

// attic leaves (both forget each other) and joins again later with its
// old feed.db, after studio collected a tombstone. Its old copy, pushed
// before it has studio's, is refused whole (ErrBehind): nothing kept,
// nothing dropped. Leaving empties attic's feed (Leave resets it), so once
// it has rejoined the deleted key doesn't come back.
func TestRejoinWithOldCopyDoesNotResurrect(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("link", "x", true))
	send(t, a, b)
	must(t, a.f.Forget("attic"))
	must(t, b.f.Forget("studio"))
	must(t, a.f.Delete("link", "x"))
	a.w.step(31 * 24 * time.Hour)
	b.w.step(31 * 24 * time.Hour)
	if n, err := a.f.Collect(nil); err != nil || n != 1 {
		t.Fatalf("collect %d %v", n, err)
	}
	old, _ := b.f.Next("studio")
	if _, err := a.f.Apply("attic", old); !errors.Is(err, feed.ErrBehind) {
		t.Fatalf("attic's old copy, before it has studio's: %v, want ErrBehind", err)
	}
	if got := list(t, a, "link"); len(got) != 0 {
		t.Fatalf("studio kept part of a refused batch: %v", got)
	}
	must(t, b.f.Reset(feed.ResetLeft)) // attic left: Leave empties its feed
	send(t, a, b)
	send(t, b, a)
	for _, m := range []*machine{a, b} {
		if got := list(t, m, "link"); len(got) != 0 {
			t.Fatalf("%s: a key deleted and collected came back: %v", m.name, got)
		}
	}
}

// attic loses its copy and pushes first, with studio having nothing new:
// attic's batch says it has nothing of studio's copy, so studio sends
// everything again.
func TestPeerThatLostItsCopyIsNoticedFromItsPush(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("project", "p1/name", "web"))
	send(t, a, b)
	must(t, b.f.Close())
	for _, s := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(b.path + s)
	}
	b.open(t)
	send(t, b, a)
	nb, _ := a.f.Next("attic")
	if nb.Upto == nb.From {
		t.Fatalf("studio didn't notice attic lost its copy (next batch from %d to %d); attic has %v", nb.From, nb.Upto, list(t, b, "project"))
	}
}

// 200 values near MaxValue, all "<", which json.Marshal escapes as six
// bytes each: a batch still stays under the 16 MiB the receiver reads.
func TestBatchStaysUnderTheBodyLimit(t *testing.T) {
	a := newMachine(t, "studio")
	v := strings.Repeat("<", 60<<10)
	for i := range 200 {
		must(t, a.f.Put("note", strings.Repeat("k", 3)+string(rune('a'+i%26))+string(rune('a'+i/26)), v))
	}
	nb, err := a.f.Next("attic")
	must(t, err)
	body, _ := json.Marshal(nb)
	if len(body) > 16<<20 {
		t.Fatalf("a batch of %d entries is %d MiB on the wire, over the 16 MiB a machine reads", len(nb.Entries), len(body)>>20)
	}
}

// wire sends from's batches to to as the link does: through json.Marshal
// (post) and json.Decode (ServeFeed).
func wire(t *testing.T, from, to *machine) error {
	t.Helper()
	for range 100 {
		b, err := from.f.Next(to.name)
		must(t, err)
		body, _ := json.Marshal(b)
		var got feed.Batch
		must(t, json.Unmarshal(body, &got))
		have, err := to.f.Apply(from.name, got)
		if err != nil {
			return err
		}
		must(t, from.f.Ack(to.name, b.Epoch, have))
		if b.Upto == b.From && have == b.Upto {
			return nil
		}
	}
	t.Fatal("no end")
	return nil
}

// A value that is 30 KiB of "<" goes through json.Marshal as 180 KiB of
// escapes; the peer counts it as the 30 KiB it stands for and takes it,
// and the entry after it too.
func TestValueWithHTMLCharactersCrossesTheWire(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("note", "n", strings.Repeat("<", 30<<10)))
	must(t, a.f.Put("note", "m", "after"))
	if err := wire(t, a, b); err != nil {
		t.Fatalf("attic refuses studio's feed: %v", err)
	}
	if got := list(t, b, "note"); len(got) != 2 {
		t.Fatalf("attic has %d of studio's 2 notes", len(got))
	}
}

// attic's pushes to studio don't get through for a month (one-way
// reachability), while studio's reach attic. studio collects a tombstone;
// attic's write from before it then arrives. attic has every tombstone
// studio collected, so its write is new, not a deleted value: it is taken
// in.
func TestEntryFromAPeerThatHasTheTombstonesIsKept(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, b.f.Put("project", "z", "attic's"))
	a.w.step(time.Second)
	must(t, a.f.Put("link", "y", true))
	must(t, a.f.Delete("link", "y"))
	send(t, a, b)
	a.w.step(31 * 24 * time.Hour)
	b.w.step(31 * 24 * time.Hour)
	if n, _ := a.f.Collect([]string{"attic"}); n != 1 {
		t.Fatalf("collected %d", n)
	}
	send(t, b, a)
	if _, ok := list(t, a, "project")["z"]; !ok {
		t.Fatalf("studio %v, attic %v: attic's write was dropped as stale", list(t, a, "project"), list(t, b, "project"))
	}
}

// Two machines, each used alone for months; studio collected a tombstone.
// attic joins studio and pushes first, before it has studio's copy: the
// batch is refused whole (ErrBehind) and nothing of it is kept or marked
// as had. studio's push brings attic studio's copy; attic's next push goes
// through, and attic's own older project is on both.
func TestJoinersOlderDataIsKept(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, b.f.Put("project", "old", "attic's"))
	b.w.step(time.Hour)
	a.w.step(2 * time.Hour)
	must(t, a.f.Delete("setting", "tmp"))
	a.w.step(31 * 24 * time.Hour)
	b.w.step(31 * 24 * time.Hour)
	if n, _ := a.f.Collect(nil); n != 1 {
		t.Fatalf("collected %d", n)
	}
	first, _ := b.f.Next("studio") // attic joined; its push goes first
	if _, err := a.f.Apply("attic", first); !errors.Is(err, feed.ErrBehind) {
		t.Fatalf("attic's first push, before it has studio's copy: %v, want ErrBehind", err)
	}
	send(t, a, b)
	send(t, b, a)
	for _, m := range []*machine{a, b} {
		if _, ok := list(t, m, "project")["old"]; !ok {
			t.Fatalf("%s: %v: the joiner's own older project was lost", m.name, list(t, m, "project"))
		}
	}
}
