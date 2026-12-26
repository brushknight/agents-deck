package feeddb_test

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"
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

// attic's feed.db goes back to an earlier state (a backup restored, or the
// last commits lost on power loss with synchronous=NORMAL). It reuses seq
// numbers; studio already confirmed them, so the new writes never reach it.
func TestReviewRollbackLosesWrites(t *testing.T) {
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
		t.Fatalf("studio never got k4: %v", list(t, a, "p"))
	}
}

// attic leaves (both forget each other) and joins again later with its
// old feed.db; studio collected the tombstone meanwhile: the key is back.
func TestReviewRejoinResurrects(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	must(t, a.f.Put("link", "x", true))
	send(t, a, b)
	must(t, a.f.Forget("attic"))
	must(t, b.f.Forget("studio"))
	must(t, a.f.Delete("link", "x"))
	a.w.step(31 * 24 * time.Hour)
	if n, err := a.f.Collect(nil); err != nil || n != 1 {
		t.Fatalf("collect %d %v", n, err)
	}
	send(t, b, a) // attic joined again
	if got := list(t, a, "link"); len(got) != 0 {
		t.Fatalf("studio: deleted key came back: %v", got)
	}
}

// attic loses its copy and pushes first: studio has nothing new, so its
// next batch is empty (Upto == From) and a checked link sends nothing.
func TestReviewPeerLostCopyNotNoticed(t *testing.T) {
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
		t.Fatalf("studio thinks attic is up to date (from %d); attic has %v", nb.From, list(t, b, "project"))
	}
}

// 200 values within MaxValue, but json.Marshal escapes <, >, & as <:
// the batch is far over the 16 MiB the receiver reads.
func TestReviewBatchOverBody(t *testing.T) {
	a := newMachine(t, "studio")
	v := strings.Repeat("<", 60<<10)
	for i := range 200 {
		must(t, a.f.Put("note", strings.Repeat("k", 3)+string(rune('a'+i%26))+string(rune('a'+i/26)), v))
	}
	nb, err := a.f.Next("attic")
	must(t, err)
	body, _ := json.Marshal(nb)
	if len(body) > 16<<20 {
		t.Fatalf("batch of %d entries is %d MiB on the wire", len(nb.Entries), len(body)>>20)
	}
}
