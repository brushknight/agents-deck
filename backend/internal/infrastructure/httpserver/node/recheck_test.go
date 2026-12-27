package node

// Recheck proofs for PR #366 (feed CAs from member records). Package node.

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// R1: evil, an ordinary member (node scope is admin by default), linked
// with attic, introduces "studio" to attic with a CA evil holds. Attic is
// not linked with studio, so the record is taken, and from then on evil
// signs feed entries as studio and attic takes them in, as studio's.
// It also replaces a genuine record of studio that honest garage wrote.
func TestRecheckMemberInjectsCAForAnotherName(t *testing.T) {
	attic, garage, evil, studio := sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "evil"), sealedNamed(t, "studio")
	fake := sealedNamed(t, "studio") // a CA and feed key evil holds, in studio's name
	attic.Devices = &devices.Registry{Path: filepath.Join(attic.Dir, "devices.json"), Files: filestore.JSON{}}
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	// Honest: garage introduced the real studio; attic holds that record.
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attic.takeMember(r); err != nil {
		t.Fatal(err)
	}
	if attic.feedCAs()["studio"] != string(studio.CA.PEM) {
		t.Fatal("setup: studio's CA")
	}

	// Evil introduces "studio" with its own CA, later.
	time.Sleep(5 * time.Millisecond)
	fr, err := evil.record("studio", string(fake.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: fr})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	t.Logf("introduce: %d %v", code, out)

	e := replica.Entry{Kind: replica.Register, Collection: "project", Key: "p1/name", Value: []byte(`"owned"`),
		Stamp: clock.Timestamp{Wall: time.Now().UnixMilli(), Node: "studio"}}
	fake.FeedSealer.Seal(&e) // signed by evil's key, bound by evil's CA, in studio's name
	if _, err := attic.Feed.Apply("evil", feed.Batch{Epoch: "e1", From: 0, Upto: 1, Entries: []replica.Entry{e}}); err != nil {
		t.Fatal(err)
	}
	if attic.feedCAs()["studio"] == string(fake.CA.PEM) {
		t.Errorf("INJECTED: attic now checks studio's seals against evil's CA")
	}
	if l, _ := attic.Feed.List("project"); len(l) == 1 {
		t.Errorf("FORGED: attic took in an entry evil wrote in studio's name: %v", l)
	}
}
