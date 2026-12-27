package feeddb_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// sealedMachine is a machine in a workspace: a CA, a feed key, and the
// CAs it trusts (its own and the machines it joined), which the test
// changes to remove or introduce one.
type sealedMachine struct {
	*machine
	ca     *pki.CA
	sealer *pki.FeedSealer

	mu      sync.Mutex
	trusts  map[string]string // name → CA PEM
	dropped []error
}

func newSealed(t *testing.T, name string) *sealedMachine {
	t.Helper()
	dir := t.TempDir()
	ks := pki.FileKeystore{Dir: filepath.Join(dir, "keys")}
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, name)
	must(t, err)
	s, err := pki.LoadFeedSealer(ks, ca, name)
	must(t, err)
	m := &sealedMachine{machine: newMachine(t, name), ca: ca, sealer: s, trusts: map[string]string{name: string(ca.PEM)}}
	m.seal(t)
	return m
}

// seal has the machine seal its writes and check what it takes in, as
// the node manager sets it up (WireFeed).
func (m *sealedMachine) seal(t *testing.T) {
	t.Helper()
	must(t, m.f.UseSeals(m.sealer, &pki.FeedVerifier{CAs: m.cas}))
	m.f.OnDropped(func(_ string, why error, _ replica.Entry) { m.dropped = append(m.dropped, why) })
}

func (m *sealedMachine) cas() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.trusts))
	for k, v := range m.trusts {
		out[k] = v
	}
	return out
}

func (m *sealedMachine) trust(others ...*sealedMachine) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range others {
		m.trusts[o.name] = string(o.ca.PEM)
	}
}

func (m *sealedMachine) untrust(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.trusts, name)
}

// join: every machine trusts every other (each pair joined).
func join(ms ...*sealedMachine) {
	for _, m := range ms {
		m.trust(ms...)
	}
}

func dropsOf(m *sealedMachine, target error) int {
	n := 0
	for _, e := range m.dropped {
		if errors.Is(e, target) {
			n++
		}
	}
	return n
}

// apply sends one batch, changed in transit by edit, from from to to.
func apply(t *testing.T, from, to *machine, edit func(*feed.Batch)) {
	t.Helper()
	b, err := from.f.Next(to.name)
	must(t, err)
	edit(&b)
	have, err := to.f.Apply(from.name, b)
	must(t, err)
	must(t, from.f.Ack(to.name, b.Epoch, have))
}

// sendJSON is send with each batch through json.Marshal and back, as it
// goes on the wire: values come with Go's HTML escapes ("<" as "\u003c").
func sendJSON(t *testing.T, from, to *machine) {
	t.Helper()
	for range 100 {
		b, err := from.f.Next(to.name)
		must(t, err)
		raw, err := json.Marshal(b)
		must(t, err)
		var got feed.Batch
		must(t, json.Unmarshal(raw, &got))
		have, err := to.f.Apply(from.name, got)
		must(t, err)
		must(t, from.f.Ack(to.name, b.Epoch, have))
		if b.Upto == b.From && have == b.Upto {
			return
		}
	}
	t.Fatalf("%s to %s: no end", from.name, to.name)
}

// A peer that rewrites the stamp of its own entry to name another machine
// (studio), keeping its own seal, or dropping the seal as an older version
// would, gets neither in: both are left out and told.
func TestSealForgedEntryFromPeerIsDropped(t *testing.T) {
	studio, evil, attic := newSealed(t, "studio"), newSealed(t, "evil"), newSealed(t, "attic")
	join(studio, evil, attic)

	must(t, evil.f.Put("setting", "startOn", "evil"))
	must(t, evil.f.Add("project", "p1/folders", "studio:/src"))
	apply(t, evil.machine, attic.machine, func(b *feed.Batch) {
		b.Entries[0].Stamp.Node = "studio" // written by studio, it says; evil's seal
		b.Entries[1].Stamp.Node = "studio"
		b.Entries[1].Seal = nil // and one as an older version sends it
	})
	if got := list(t, attic.machine, "setting"); len(got) != 0 {
		t.Errorf("a forged entry was taken in: %v", got)
	}
	if got := members(t, attic.machine, "project", "p1/folders"); len(got) != 0 {
		t.Errorf("a forged add was taken in: %v", got)
	}
	if dropsOf(attic, replica.ErrBadSeal) != 1 || dropsOf(attic, replica.ErrUnsealed) != 1 {
		t.Errorf("drops told: %v", attic.dropped)
	}

	// Forging the receiver itself doesn't work either.
	evil.w.step(time.Second)
	must(t, evil.f.Put("setting", "tidy", true))
	apply(t, evil.machine, attic.machine, func(b *feed.Batch) {
		for i := range b.Entries {
			b.Entries[i].Stamp.Node = "attic"
		}
	})
	if got := list(t, attic.machine, "setting"); len(got) != 0 {
		t.Errorf("an entry forged as the receiver was taken in: %v", got)
	}

	// The same entries as evil wrote them are taken in, as evil's.
	evil.w.step(time.Second)
	must(t, evil.f.Put("setting", "startOn", "evil"))
	send(t, evil.machine, attic.machine)
	st, err := attic.f.ListStamped("setting")
	must(t, err)
	if s := st["startOn"]; s.Stamp.Node != "evil" || !s.Proven {
		t.Errorf("evil's own write: %+v", s)
	}
}

// A dropped entry doesn't move the receiver's clock: a forged stamp a
// minute ahead leaves attic's next write stamped by attic's own time.
func TestSealDroppedEntryDoesNotMoveTheClock(t *testing.T) {
	evil, attic := newSealed(t, "evil"), newSealed(t, "attic")
	join(evil, attic)
	ahead := start.Add(time.Minute).UnixMilli()
	must(t, evil.f.Put("setting", "x", 1))
	apply(t, evil.machine, attic.machine, func(b *feed.Batch) {
		b.Entries[0].Stamp.Node, b.Entries[0].Stamp.Wall = "studio", ahead // studio isn't known here
	})
	must(t, attic.f.Put("setting", "y", 2))
	st, err := attic.f.ListStamped("setting")
	must(t, err)
	if w := st["y"].Stamp.Wall; w >= ahead {
		t.Errorf("attic's clock followed a dropped entry: %d >= %d", w, ahead)
	}
}

// An entry relayed by a third machine keeps its writer's seal, and the
// receiver checks it against the writer, not the relay.
func TestSealRelayedEntryVerifies(t *testing.T) {
	studio, garage, attic := newSealed(t, "studio"), newSealed(t, "garage"), newSealed(t, "attic")
	join(studio, garage, attic)

	must(t, studio.f.Put("project", "p1/name", "web <b>&</b>")) // HTML escapes on the way don't matter
	must(t, studio.f.Add("project", "p1/folders", "studio:/src/web"))
	must(t, garage.f.Add("project", "p1/folders", "garage:/w"))
	send(t, studio.machine, garage.machine)
	garage.w.step(time.Second)
	must(t, garage.f.Remove("project", "p1/folders", "studio:/src/web")) // garage seals the removal of studio's add
	sendJSON(t, garage.machine, attic.machine)                           // studio never talks to attic

	if len(attic.dropped) != 0 {
		t.Fatalf("relayed entries left out: %v", attic.dropped)
	}
	var name string
	if ok, err := attic.f.Get("project", "p1/name", &name); !ok || err != nil || name != "web <b>&</b>" {
		t.Errorf("attic has %q (%v, %v)", name, ok, err)
	}
	by, err := attic.f.MembersBy("project", "p1/folders")
	must(t, err)
	if len(by) != 1 || by[0].Elem != "garage:/w" || len(by[0].By) != 1 || by[0].By[0] != "garage" {
		t.Errorf("attic's folders: %+v", by)
	}
	st, err := attic.f.ListStamped("project")
	must(t, err)
	if s := st["p1/name"]; s.Stamp.Node != "studio" || !s.Proven {
		t.Errorf("relayed write: %+v", s)
	}
}

// Once a machine is removed here (its CA no longer trusted), what it
// writes is left out, even relayed by a machine that still trusts it.
// What it wrote before stays.
func TestSealRemovedMachinesNewEntriesAreDropped(t *testing.T) {
	studio, garage, attic := newSealed(t, "studio"), newSealed(t, "garage"), newSealed(t, "attic")
	join(studio, garage, attic)

	must(t, garage.f.Put("setting", "before", 1))
	send(t, garage.machine, studio.machine)
	send(t, studio.machine, attic.machine)

	attic.untrust("garage") // removed on attic; studio hasn't heard yet
	garage.w.step(time.Second)
	must(t, garage.f.Put("setting", "after", 2))
	send(t, garage.machine, studio.machine)
	send(t, studio.machine, attic.machine)

	got := list(t, attic.machine, "setting")
	if got["before"] != "1" || got["after"] != "" {
		t.Errorf("attic has %v", got)
	}
	if dropsOf(attic, replica.ErrUnknownWriter) != 1 {
		t.Errorf("drops: %v", attic.dropped)
	}
}

// Entries from a machine not known here yet are left out, and come in once
// it is (Refetch: every machine sends everything again).
func TestSealUnknownWriterComesInOnceKnown(t *testing.T) {
	studio, garage, attic := newSealed(t, "studio"), newSealed(t, "garage"), newSealed(t, "attic")
	join(studio, garage)
	join(garage, attic) // attic hasn't met studio

	must(t, studio.f.Put("setting", "s", 1))
	send(t, studio.machine, garage.machine)
	send(t, garage.machine, attic.machine)
	if got := list(t, attic.machine, "setting"); len(got) != 0 {
		t.Fatalf("an entry from an unknown writer was taken in: %v", got)
	}

	attic.trust(studio)
	must(t, attic.f.Refetch())
	send(t, garage.machine, attic.machine)
	if got := list(t, attic.machine, "setting"); got["s"] != "1" {
		t.Errorf("after learning studio, attic has %v", got)
	}
}

// A workspace with an older version in it: the old machine (no seals, no
// checks) takes in what the new one writes; the new one leaves out what
// the old one writes, and what it passes on without the seals. Once the
// old machine is upgraded, it seals what it wrote before, and that comes
// in.
func TestSealMixedVersions(t *testing.T) {
	studio := newSealed(t, "studio")
	old := newSealed(t, "attic")
	join(studio, old)
	must(t, old.f.UseSeals(nil, nil)) // the older build: neither seals nor checks

	must(t, studio.f.Put("setting", "s", 1))
	must(t, old.f.Put("setting", "o", 2))
	send(t, studio.machine, old.machine)
	send(t, old.machine, studio.machine)

	if got := list(t, old.machine, "setting"); got["s"] != "1" || got["o"] != "2" {
		t.Errorf("the old machine has %v", got)
	}
	if got := list(t, studio.machine, "setting"); got["s"] != "1" || got["o"] != "" {
		t.Errorf("the new machine has %v", got)
	}
	if dropsOf(studio, replica.ErrUnsealed) != 1 {
		t.Errorf("drops: %v", studio.dropped)
	}

	// What the old machine passes on, it sends without the seals (it
	// doesn't know them): left out too.
	garage := newSealed(t, "garage")
	join(studio, old, garage)
	studio.w.step(time.Second)
	must(t, studio.f.Put("setting", "relayed", 3))
	send(t, studio.machine, old.machine)
	for {
		b, err := old.f.Next("garage")
		must(t, err)
		for i := range b.Entries {
			b.Entries[i].Seal, b.Entries[i].RmSeal = nil, nil
		}
		have, err := garage.f.Apply("attic", b)
		must(t, err)
		must(t, old.f.Ack("garage", b.Epoch, have))
		if b.Upto == b.From {
			break
		}
	}
	if got := list(t, garage.machine, "setting"); len(got) != 0 {
		t.Errorf("garage took in unsealed relays: %v", got)
	}

	// The old machine is upgraded: it seals its earlier writes, and they
	// go out again.
	old.seal(t)
	send(t, old.machine, studio.machine)
	if got := list(t, studio.machine, "setting"); got["o"] != "2" {
		t.Errorf("after the upgrade the new machine has %v", got)
	}
}

// A merge of 10,000 sealed entries, every one checked, stays fast: about
// as fast as the same merge without seals (CI runs with -race, which
// slows both alike, so the bound is relative).
func TestSealMerge10kStaysFast(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	const n = 10000
	merge := func(sealed bool) time.Duration {
		studio, attic := newSealed(t, "studio"), newSealed(t, "attic")
		join(studio, attic)
		if !sealed {
			must(t, studio.f.UseSeals(nil, nil))
			must(t, attic.f.UseSeals(nil, nil))
		}
		ops := make([]feed.Op, 0, 500)
		for i := range n {
			ops = append(ops, feed.PutOp("project", fmt.Sprintf("p%d/name", i), fmt.Sprintf("project %d", i)))
			if len(ops) == cap(ops) {
				must(t, studio.f.Do(ops...))
				ops = ops[:0]
			}
		}
		began := time.Now()
		send(t, studio.machine, attic.machine)
		took := time.Since(began)
		if got := list(t, attic.machine, "project"); len(got) != n || len(attic.dropped) != 0 {
			t.Fatalf("attic has %d entries, %d left out", len(got), len(attic.dropped))
		}
		return took
	}
	plain, sealed := merge(false), merge(true)
	t.Logf("10k entries merged: %s without seals, %s sealed and checked", plain, sealed)
	if sealed > 2*plain+2*time.Second {
		t.Errorf("checking seals made a 10k merge %s, against %s without", sealed, plain)
	}
}

// An older build that changes a sealed entry leaves the seal of the
// version it replaced, and doesn't keep where the change was made: the
// next start of this build drops the seals and the origin of every entry
// changed since it last wrote, and asks every machine for theirs. Those in
// its name that mean the same whoever wrote them (a project's name) are
// sealed again as they are; the others (a setting) stay unsealed.
func TestSealsAnOlderBuildLeftStaleAreDropped(t *testing.T) {
	studio, attic := newSealed(t, "studio"), newSealed(t, "attic")
	join(studio, attic)
	must(t, studio.f.Put("project", "p1/name", 1))
	must(t, studio.f.Put("setting", "a", 1))
	must(t, attic.f.Put("setting", "b", 2))
	both(t, studio.machine, attic.machine)
	must(t, studio.f.Close())

	// The older build changes every entry in place, seals untouched.
	db, err := sql.Open("sqlite", "file:"+studio.path)
	must(t, err)
	for _, q := range []string{
		`UPDATE entries SET value = '9', wall = wall + 1000, seq = seq + 10`,
		`UPDATE meta SET v = CAST(v AS INTEGER) + 10 WHERE k = 'seq'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	must(t, db.Close())

	studio.open(t)
	studio.seal(t)
	es, _, _, err := func() ([]replica.Entry, []int64, int64, error) {
		d, err := feeddb.Open(studio.path)
		if err != nil {
			return nil, nil, 0, err
		}
		defer d.Close()
		return d.Since(0, 10)
	}()
	must(t, err)
	for _, e := range es {
		// p1/name, in studio's name, means the same whoever wrote it: sealed
		// again as it is now. a may depend on who wrote it; b is attic's.
		if sealed := e.Seal != nil; sealed != (e.Key == "p1/name") {
			t.Errorf("%s after an older build changed it: sealed %v", e.Key, sealed)
		}
	}
	send(t, studio.machine, attic.machine)
	if got := list(t, attic.machine, "setting"); got["a"] != "1" || got["b"] != "2" {
		t.Errorf("attic's settings after the older build's changes: %v, want a=1 (studio's change unsealed) b=2", got)
	}
	if got := list(t, attic.machine, "project"); got["p1/name"] != "9" {
		t.Errorf("attic's project name: %v, want 9 (studio's, sealed again)", got)
	}
}
