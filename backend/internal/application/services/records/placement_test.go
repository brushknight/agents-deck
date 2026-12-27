package records_test

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
)

// Where new agents start is a workspace setting: set on one machine, the
// same on the other; two machines setting two tags at once keep both.
func TestPlacementSyncs(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	must(t, a.settings.SetStartOn("attic"))
	must(t, a.settings.SetStartTag("iOS", "studio"))
	must(t, b.settings.SetStartTag("web", "attic"))
	sync2(t, a, b)
	for _, m := range []*machine{a, b} {
		r := m.settings.Placement()
		if r.Default != "attic" || r.Tags["ios"] != "studio" || r.Tags["web"] != "attic" || len(r.Tags) != 2 {
			t.Fatalf("%s: %+v", m.name, r)
		}
	}
	must(t, b.settings.SetStartTag("ios", ""))
	must(t, b.settings.SetStartOn(""))
	sync2(t, a, b)
	if r := a.settings.Placement(); r.Default != "" || len(r.Tags) != 1 {
		t.Fatalf("after removing: %+v", r)
	}
	if err := a.settings.SetStartOn("../etc"); err != records.ErrPlacement {
		t.Fatalf("a bad machine: %v", err)
	}
	if err := a.settings.SetStartTag("a tag", "attic"); err != records.ErrPlacement {
		t.Fatalf("a bad tag: %v", err)
	}
}

// A machine can write anything on the feed: what isn't a machine's name
// or a tag is left out when the rules are read.
func TestPlacementFromTheFeedIsChecked(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	must(t, a.f.Do(
		feed.PutOp(records.CollSettings, records.SettingStartOn, "attic\x1b]52;c;x\a"),
		feed.PutOp(records.CollSettings, "startByTag/ios", "/work/elsewhere"),
		feed.PutOp(records.CollSettings, "startByTag/bad tag", "attic"),
		feed.PutOp(records.CollSettings, "startByTag/web", 7),
		feed.PutOp(records.CollSettings, "startByTag/api", "cellar"),
	))
	r := a.settings.Placement()
	if r.Default != "" || len(r.Tags) != 1 || r.Tags["api"] != "cellar" {
		t.Fatalf("%+v", r)
	}
}
