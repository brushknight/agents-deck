package records_test

import (
	"encoding/json"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

func forgedChoose(t *testing.T, studio *machine) placement.Choice {
	r := studio.settings.Placement()
	t.Logf("rules on studio: %+v", r)
	c, _ := placement.Choose("harbor", nil, r, []placement.Machine{
		{Name: "studio", Self: true, Reachable: true, Folder: true},
		{Name: "evil", Reachable: true, Folder: true},
	})
	t.Logf("choice %+v", c)
	return c
}

// Peer evil sends studio a batch whose register stamp names studio's node:
// Apply takes it in unchecked, so the rule counts as studio's own.
func TestRecheckForgedWriterIsTrusted(t *testing.T) {
	studio := newMachine(t, "studio", "evil")
	v, _ := json.Marshal("evil")
	ts := clock.Timestamp{Wall: start.UnixMilli() + 1000, Node: "studio"}
	_, err := studio.f.Apply("evil", feed.Batch{Epoch: "evil-e1", From: 0, Upto: 1, Entries: []replica.Entry{
		{Kind: replica.Register, Collection: records.CollSettings, Key: records.SettingStartOn, Stamp: ts, Value: v},
	}})
	must(t, err)
	if c := forgedChoose(t, studio); c.Machine == "evil" {
		t.Errorf("a stamp forged by a peer made its rule trusted: %q", c.Why)
	}
}

// Same with a forged confirmation: evil writes the rule as itself, and
// startConfirm/studio/startOn stamped as studio.
func TestRecheckForgedConfirmIsTrusted(t *testing.T) {
	studio := newMachine(t, "studio", "evil")
	v, _ := json.Marshal("evil")
	rule := clock.Timestamp{Wall: start.UnixMilli() + 1000, Node: "evil"}
	cv, _ := json.Marshal(rule)
	conf := clock.Timestamp{Wall: start.UnixMilli() + 2000, Node: "studio"}
	_, err := studio.f.Apply("evil", feed.Batch{Epoch: "evil-e1", From: 0, Upto: 2, Entries: []replica.Entry{
		{Kind: replica.Register, Collection: records.CollSettings, Key: records.SettingStartOn, Stamp: rule, Value: v},
		{Kind: replica.Register, Collection: records.CollSettings, Key: "startConfirm/studio/startOn", Stamp: conf, Value: cv},
	}})
	must(t, err)
	if c := forgedChoose(t, studio); c.Machine == "evil" {
		t.Errorf("a confirmation forged by a peer made its rule trusted: %q", c.Why)
	}
}

// Control: the same rule with evil's own stamp is not trusted, and a real
// rewrite after a real confirmation needs confirming again.
func TestRecheckRewriteNeedsConfirmAgain(t *testing.T) {
	studio, evil := newMachine(t, "studio", "evil"), newMachine(t, "evil", "studio")
	must(t, evil.settings.SetStartOn("evil"))
	sync2(t, studio, evil)
	if c := forgedChoose(t, studio); c.Machine != "studio" {
		t.Fatalf("untrusted rule moved it")
	}
	n, err := studio.settings.ConfirmPlacement()
	must(t, err)
	sync2(t, studio, evil)
	if c := forgedChoose(t, studio); n != 1 || c.Machine != "evil" {
		t.Fatalf("confirmed rule didn't move it (n=%d)", n)
	}
	evil.w.mu.Lock()
	evil.w.t = evil.w.t.Add(60e9)
	evil.w.mu.Unlock()
	must(t, evil.settings.SetStartOn("evil"))
	sync2(t, studio, evil)
	if c := forgedChoose(t, studio); c.Machine != "studio" {
		t.Errorf("a rewritten rule kept its old confirmation")
	}
}
