package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// sealedManager is studio with a CA, a feed key, an audit log and a feed,
// wired as serve does.
func sealedManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	ks := pki.FileKeystore{Dir: filepath.Join(dir, "keys")}
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), ks, "studio")
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Name: "studio", CA: ca, Path: filepath.Join(dir, "machines.json"),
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
	if m.FeedSealer, err = pki.LoadFeedSealer(ks, ca, "studio"); err != nil {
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
