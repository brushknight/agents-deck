package server

import (
	"context"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
)

// exchange hands from's feed to to, as the link does.
func exchange(t *testing.T, from *feed.Service, fromName string, to *feed.Service, toName string) {
	t.Helper()
	b, err := from.Next(toName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := to.Apply(fromName, b); err != nil {
		t.Fatal(err)
	}
	if err := from.Ack(toName, b.Epoch, b.Upto); err != nil {
		t.Fatal(err)
	}
}

// Three machines: studio sends agents to attic, laptop has the rules too.
// attic leaves: studio forgets it, and no rule goes, on studio or laptop.
// A rule naming attic stays until a person drops it (--drop <rule>).
func TestPlacementRulesOutliveAMachineLeaving(t *testing.T) {
	a, y, b := newDeck(t, "studio"), newDeck(t, "attic"), newDeck(t, "laptop")
	for _, d := range []*deck{a, y, b} {
		d.s.Node.Dir = d.dir
	}
	fa, fy, fb := withFeed(t, a), withFeed(t, y), withFeed(t, b)
	for _, d := range []*deck{y, b} {
		code, _, _ := a.s.Node.Invite()
		if _, err := d.s.Node.Join(context.Background(), a.addr, code); err != nil {
			t.Fatal(err)
		}
	}
	sa := records.NewSettings(fa)
	if err := sa.SetStartOn("attic"); err != nil {
		t.Fatal(err)
	}
	if err := sa.SetStartTag("ios", "attic"); err != nil {
		t.Fatal(err)
	}
	if err := sa.SetStartTag("web", "laptop"); err != nil {
		t.Fatal(err)
	}
	exchange(t, fa, "studio", fb, "laptop")
	exchange(t, fa, "studio", fy, "attic")
	before, _ := fa.Seq()

	if _, err := y.s.Node.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.s.Node.Get("attic"); ok {
		t.Fatal("studio still lists attic after it left")
	}
	if after, _ := fa.Seq(); after != before {
		t.Fatalf("studio wrote to the shared feed when attic left: seq %d, was %d", after, before)
	}
	exchange(t, fa, "studio", fb, "laptop") // whatever studio has now reaches laptop
	for name, f := range map[string]*feed.Service{"studio": fa, "laptop": fb} {
		r := records.NewSettings(f).Placement()
		if r.Default != "attic" || r.Tags["ios"] != "attic" || r.Tags["web"] != "laptop" {
			t.Errorf("%s's rules after attic left: %+v", name, r)
		}
	}

	w := sa.Placement().Writers[""]
	dropped, _, err := sa.DropRules([]placement.Confirm{{Rule: w.Key, Stamp: w.Stamp}})
	if err != nil || len(dropped) != 1 {
		t.Fatalf("drop startOn: %v, %v", dropped, err)
	}
	if r := sa.Placement(); r.Default != "" || r.Tags["ios"] != "attic" || r.Tags["web"] != "laptop" {
		t.Errorf("rules left after dropping startOn: %+v", r)
	}
}
