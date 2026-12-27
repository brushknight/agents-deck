package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// sealedManager is studio with a CA, a feed key, an audit log and a feed,
// wired as serve does.
func sealedManager(t *testing.T) *Manager { return sealedNamed(t, "studio") }

// sealedNamed is sealedManager for a machine of that name.
func sealedNamed(t *testing.T, name string) *Manager {
	t.Helper()
	return openManager(t, t.TempDir(), name)
}

// openManager is sealedNamed on a data folder that may hold one already: a
// restart.
func openManager(t *testing.T, dir, name string) *Manager {
	t.Helper()
	ks := pki.FileKeystore{Dir: filepath.Join(dir, "keys")}
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, name)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: name, CA: ca, Path: filepath.Join(dir, "machines.json"),
		Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
	m.Dir = dir
	db, err := feeddb.Open(filepath.Join(dir, feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	f, err := feed.New(db, m.HLC(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	m.Feed = f
	if m.FeedSealer, err = pki.LoadFeedSealer(ks, ca, name); err != nil {
		t.Fatal(err)
	}
	m.WireFeed()
	return m
}

func auditLines(t *testing.T, m *Manager) []string {
	t.Helper()
	b, err := os.ReadFile(m.Audit.Path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.Contains(l, `"feed-drop"`) {
			out = append(out, l)
		}
	}
	return out
}

// An entry forged in this machine's own name is left out and audited; a
// stream of them makes one line per DropAuditEvery, counting the rest.
func TestFeedForgedEntriesAuditedOncePerWhile(t *testing.T) {
	m := sealedManager(t)
	base := time.Now()
	at := func(d time.Duration) { m.SetClock(func() time.Time { return base.Add(d) }) }
	at(0)
	forged := func(i int) feed.Batch {
		e := replica.Entry{Kind: replica.Register, Collection: "setting", Key: "startOn",
			Stamp: clock.Timestamp{Wall: base.UnixMilli() + int64(i), Node: "studio"}, Value: []byte(`"attic"`)}
		return feed.Batch{Epoch: "e1", From: int64(i), Upto: int64(i + 1), Entries: []replica.Entry{e}}
	}
	for i := range 5 {
		if _, err := m.Feed.Apply("attic", forged(i)); err != nil {
			t.Fatal(err)
		}
	}
	if l, _ := m.Feed.List("setting"); len(l) != 0 {
		t.Fatalf("a forged entry was taken in: %v", l)
	}
	if got := auditLines(t, m); len(got) != 1 || !strings.Contains(got[0], "without its writer's seal") {
		t.Fatalf("audit after 5 forged entries: %q", got)
	}
	at(DropAuditEvery)
	if _, err := m.Feed.Apply("attic", forged(5)); err != nil {
		t.Fatal(err)
	}
	got := auditLines(t, m)
	if len(got) != 2 || !strings.Contains(got[1], "5 left out for this since the last line") {
		t.Errorf("audit after the wait: %q", got)
	}
}

// Learning a machine (a join) has every machine send the whole feed again.
func TestFeedAskedAgainWhenAMachineJoins(t *testing.T) {
	m := sealedManager(t)
	if have, err := m.Feed.Apply("attic", feed.Batch{Epoch: "e1", From: 0, Upto: 5}); err != nil || have != 5 {
		t.Fatalf("first batch: %d, %v", have, err)
	}
	if err := m.put(Machine{Name: "garage", CA: "garage's CA"}); err != nil {
		t.Fatal(err)
	}
	if have, err := m.Feed.Apply("attic", feed.Batch{Epoch: "e1", From: 5, Upto: 6}); err != nil || have != 0 {
		t.Errorf("after garage joined, attic's next batch: %d, %v; want 0 (send everything again)", have, err)
	}
	// The same machine again, unchanged: not asked again.
	if _, err := m.Feed.Apply("attic", feed.Batch{Epoch: "e1", From: 0, Upto: 6}); err != nil {
		t.Fatal(err)
	}
	if err := m.put(Machine{Name: "garage", CA: "garage's CA", Address: "192.0.2.20:7341"}); err != nil {
		t.Fatal(err)
	}
	if have, _ := m.Feed.Apply("attic", feed.Batch{Epoch: "e1", From: 6, Upto: 7}); have != 7 {
		t.Errorf("a new address asked for the feed again: %d", have)
	}
}

// Three machines: studio and garage are linked, garage and attic are
// linked, studio and attic aren't. Studio's entries, relayed by garage,
// are left out on attic until attic knows studio's CA, and taken in once
// garage's record of studio comes (the feed is asked for again then).
func TestFeedRelayedFromAMemberKnownThroughItsRecord(t *testing.T) {
	studio, garage, attic := sealedNamed(t, "studio"), sealedNamed(t, "garage"), sealedNamed(t, "attic")
	link := func(m, x *Manager) {
		t.Helper()
		if err := m.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	link(studio, garage)
	link(garage, studio)
	link(garage, attic)
	link(attic, garage)

	e := replica.Entry{Kind: replica.Register, Collection: "project", Key: "p1/name", Value: []byte(`"web"`),
		Stamp: clock.Timestamp{Wall: time.Now().UnixMilli(), Node: "studio"}}
	studio.FeedSealer.Seal(&e)
	relay := func(from, upto int64) int64 { // garage passes studio's entry on to attic
		t.Helper()
		have, err := attic.Feed.Apply("garage", feed.Batch{Epoch: "e1", From: from, Upto: upto, Entries: []replica.Entry{e}})
		if err != nil {
			t.Fatal(err)
		}
		return have
	}
	relay(0, 1)
	if l, _ := attic.Feed.List("project"); len(l) != 0 {
		t.Fatalf("taken in from a writer attic doesn't know: %v", l)
	}

	// Garage introduced studio: its record of studio reaches attic.
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(r); !ok || err != nil {
		t.Fatalf("garage's record of studio: %v, %v", ok, err)
	}
	if have := relay(1, 2); have != 0 {
		t.Fatalf("after studio's record, garage's next batch: have %d, want 0 (send everything again)", have)
	}
	relay(0, 1)
	if l, _ := attic.Feed.List("project"); len(l) != 1 {
		t.Fatalf("studio's entry relayed by garage, studio known through its record: %v", l)
	}

	// A record that changes nothing doesn't ask for the feed again.
	if ok, _ := attic.takeMember(r); ok {
		t.Fatal("the same record taken twice")
	}
	if have := relay(1, 2); have != 2 {
		t.Errorf("the same record asked for the feed again: have %d", have)
	}
}

// A linked machine's pinned CA wins over the one in its member record.
func TestFeedCAsPinnedWinsOverRecord(t *testing.T) {
	garage, attic, studio := sealedNamed(t, "garage"), sealedNamed(t, "attic"), sealedNamed(t, "studio")
	other := sealedNamed(t, "studio") // another CA in studio's name
	if err := attic.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attic.takeMember(r); err != nil {
		t.Fatal(err)
	}
	if got := attic.feedCAs()["studio"]; got != string(studio.CA.PEM) {
		t.Fatalf("studio's CA from its record: %q", got)
	}
	if err := attic.put(Machine{Name: "studio", CA: string(other.CA.PEM), CAFingerprint: other.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	if got := attic.feedCAs()["studio"]; got != string(other.CA.PEM) {
		t.Errorf("studio linked with another CA: the record's still wins")
	}
}

// A name offered with two CAs (garage's record of studio, then evil's with
// another CA) gets no CA from its record: what is written in its name is
// left out until attic is linked with it, and that is audited once.
func TestFeedCAsNoneForADisputedName(t *testing.T) {
	attic, garage, evil, studio := sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "evil"), sealedNamed(t, "studio")
	fake := sealedNamed(t, "studio")
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attic.takeMember(r); err != nil {
		t.Fatal(err)
	}
	fr, err := evil.record("studio", string(fake.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := attic.takeMember(fr); err == nil {
			t.Fatal("a record with another CA for studio was taken")
		}
	}
	if ca, ok := attic.feedCAs()["studio"]; ok {
		t.Fatalf("a disputed name still has a CA: %.40q", ca)
	}
	b, _ := os.ReadFile(attic.Audit.Path)
	if n := strings.Count(string(b), `"feed-unknown"`); n != 1 {
		t.Errorf("feed-unknown audit lines: %d, want 1", n)
	}
	// Kept over a restart (members.json), and shown.
	again := &Manager{Name: "attic", CA: attic.CA, Path: attic.Path}
	again.Dir = attic.Dir
	if _, ok := again.feedCAs()["studio"]; ok || again.Notes()["studio"].Disputed == nil {
		t.Fatal("the dispute is lost on restart")
	}
	// Linked: its pinned CA counts, but the dispute stays until an admin
	// here resolves it.
	if err := attic.put(Machine{Name: "studio", CA: string(studio.CA.PEM), CAFingerprint: studio.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	if attic.feedCAs()["studio"] != string(studio.CA.PEM) {
		t.Error("studio linked: its pinned CA isn't used")
	}
	if attic.Notes()["studio"].Disputed == nil {
		t.Error("linking cleared the dispute")
	}
}

// A dispute goes only by an admin here: removing the name here, or
// choosing its CA (Resolve). A removal from another machine leaves it.
func TestFeedDisputeOnlyAnAdminHereSettles(t *testing.T) {
	setup := func(t *testing.T) (attic, garage, studio, fake *Manager) {
		attic, garage, evil, studio := sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "evil"), sealedNamed(t, "studio")
		fake = sealedNamed(t, "studio")
		attic.Devices = &devices.Registry{Path: filepath.Join(attic.Dir, "devices.json"), Files: filestore.JSON{}}
		for _, x := range []*Manager{garage, evil} {
			if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
				t.Fatal(err)
			}
			if err := attic.Devices.AddNode(x.Name, access.Admin, "0"+x.Name, x.CA.Fingerprint(), x.CA.Fingerprint()); err != nil {
				t.Fatal(err)
			}
		}
		fr, _ := evil.record("studio", string(fake.CA.PEM), nil, false) // first: trust on first use
		_, _ = attic.takeMember(fr)
		time.Sleep(5 * time.Millisecond)
		r, _ := garage.record("studio", string(studio.CA.PEM), nil, false)
		_, _ = attic.takeMember(r)
		if attic.Notes()["studio"].Disputed == nil {
			t.Fatal("setup: not disputed")
		}
		return attic, garage, studio, fake
	}

	t.Run("a removal from another machine leaves it", func(t *testing.T) {
		attic, garage, _, fake := setup(t)
		rm, err := garage.removal("studio", fake.CA.Fingerprint())
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := attic.takeMember(rm); !ok || err != nil {
			t.Fatalf("garage's removal: %v %v", ok, err)
		}
		if attic.Notes()["studio"].Disputed == nil {
			t.Error("a removal from another machine cleared the dispute")
		}
	})
	t.Run("removed here", func(t *testing.T) {
		attic, _, _, _ := setup(t)
		if _, err := attic.Remove(context.Background(), "studio"); err != nil {
			t.Fatal(err)
		}
		if attic.Notes()["studio"].Disputed != nil {
			t.Error("removed here: still disputed")
		}
	})
	t.Run("resolved here", func(t *testing.T) {
		attic, _, studio, fake := setup(t)
		if err := attic.Resolve("studio", "no-such-fingerprint"); err == nil {
			t.Fatal("resolved to a CA it was never offered with")
		}
		if err := attic.Resolve("studio", studio.CA.Fingerprint()); err != nil {
			t.Fatal(err)
		}
		if attic.feedCAs()["studio"] != string(studio.CA.PEM) {
			t.Error("resolved: studio isn't checked against the CA chosen")
		}
		n := attic.Notes()["studio"]
		if n.Disputed != nil {
			t.Error("resolved: still disputed")
		}
		for _, r := range attic.Members() {
			if r.Name == "studio" && r.CAFingerprint != studio.CA.Fingerprint() {
				t.Errorf("resolved: the record kept has CA %s, not the one chosen", r.CAFingerprint)
			}
		}
		_ = fake
	})
	t.Run("resolved here to the CA that was refused", func(t *testing.T) {
		attic, _, studio, fake := setup(t)
		// garage's record (studio's own CA) was refused: evil's came first.
		if err := attic.Resolve("studio", studio.CA.Fingerprint()); err != nil {
			t.Fatal(err)
		}
		var kept *workspace.Member
		for _, r := range attic.Members() {
			if r.Name == "studio" {
				kept = &r
			}
		}
		if kept == nil {
			t.Fatal("resolved: no record of studio")
		}
		if kept.AddedBy != "attic" || kept.CAFingerprint != studio.CA.Fingerprint() || kept.CA != string(studio.CA.PEM) {
			t.Errorf("resolved: the record kept is %s's with CA %s, not attic's own with the CA chosen", kept.AddedBy, kept.CAFingerprint)
		}
		if len(kept.Addresses) != 0 || kept.Fresh || kept.Removed {
			t.Errorf("resolved: the record carries more than the name and the CA: %+v", *kept)
		}
		if err := pki.Verify(attic.CA.Cert, pki.PurposeMember, kept.Signed(), kept.Sig); err != nil {
			t.Errorf("resolved: the record isn't signed by attic: %v", err)
		}
		if kept.CAFingerprint == fake.CA.Fingerprint() {
			t.Error("resolved: the other CA is still kept")
		}
	})
}

// A record that gives a name a new CA asks for the feed again at most
// once per name every RefetchEvery.
func TestFeedRefetchForARecordAtMostOncePerWhile(t *testing.T) {
	attic, garage, shed := sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "shed")
	base := time.Now()
	attic.SetClock(func() time.Time { return base })
	if err := attic.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	r, err := garage.record("shed", string(shed.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// takeAsks says whether taking shed's record (forgotten here first, so
	// new again) has garage send everything again: its next batch, from
	// 5, gets have 0.
	takeAsks := func() bool {
		t.Helper()
		if _, err := attic.Feed.Apply("garage", feed.Batch{Epoch: "e1", From: 0, Upto: 5}); err != nil {
			t.Fatal(err)
		}
		attic.dropMember("shed")
		if ok, err := attic.takeMember(r); !ok || err != nil {
			t.Fatalf("shed's record: %v %v", ok, err)
		}
		have, err := attic.Feed.Apply("garage", feed.Batch{Epoch: "e1", From: 5, Upto: 6})
		if err != nil {
			t.Fatal(err)
		}
		return have == 0
	}
	if !takeAsks() {
		t.Fatal("a new member's record didn't ask for the feed again")
	}
	if takeAsks() {
		t.Error("asked again within RefetchEvery")
	}
	base = base.Add(RefetchEvery)
	if !takeAsks() {
		t.Error("not asked again after RefetchEvery")
	}
}
