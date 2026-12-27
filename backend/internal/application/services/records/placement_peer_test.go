package records_test

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
)

// P6's rename moves folders, links and spots, but not the placement rules:
// a rule naming the old name silently stops matching.
func TestReviewRenameLeavesPlacementRules(t *testing.T) {
	a := newMachine(t, "attic", "studio")
	must(t, a.settings.SetStartOn("attic"))
	must(t, a.settings.SetStartTag("ios", "attic"))
	must(t, a.f.Do(feed.PutOp(records.CollProjects, "p1/name", "harbor"), feed.AddOp(records.CollProjects, "p1/folders", "attic:/work/harbor")))
	out, err := records.Rename(a.f, []string{"attic"}, "loft")
	must(t, err)
	r := a.settings.Placement()
	t.Logf("renamed %+v; rules after rename: %+v", out, r)
	if r.Default == "attic" && r.Tags["ios"] == "attic" {
		t.Errorf("rules still name the old machine name after rename: %+v", r)
	}
}

// A peer can attest a folder of any project under its own name, and set
// startOn to itself: the "rule needs a folder there" gate holds nothing
// against it, and the rule wins over a folder on this machine.
func TestReviewPeerSteersAProjectWithAFolderHere(t *testing.T) {
	studio, evil := newMachine(t, "studio", "evil"), newMachine(t, "evil", "studio")
	must(t, studio.f.Do(feed.PutOp(records.CollProjects, "p1/name", "harbor"), feed.AddOp(records.CollProjects, "p1/folders", "studio:/work/harbor")))
	sync2(t, studio, evil)
	must(t, evil.f.Do(feed.AddOp(records.CollProjects, "p1/folders", "evil:/work/harbor"),
		feed.PutOp(records.CollSettings, records.SettingStartOn, "evil")))
	sync2(t, studio, evil)
	var elsewhere []string
	for _, p := range studio.projects.List() {
		for _, f := range p.Elsewhere {
			elsewhere = append(elsewhere, f.Machine+":"+f.Folder)
		}
	}
	r := studio.settings.Placement()
	t.Logf("studio sees elsewhere=%v rules=%+v", elsewhere, r)
	c, err := placement.Choose("harbor", nil, r, []placement.Machine{
		{Name: "studio", Self: true, Reachable: true, Folder: true},
		{Name: "evil", Reachable: true, Folder: len(elsewhere) == 1},
	})
	t.Logf("choice %+v err %v", c, err)
	if c.Machine == "evil" {
		t.Errorf("a peer's own write moved a start of a project with a folder here to the peer: %q", c.Why)
	}
}

// A rule another machine wrote is trusted here once confirmed as shown,
// until it is written again; a rule this machine wrote is trusted; the
// trust is kept in this machine's own file, never on the feed.
func TestPlacementConfirm(t *testing.T) {
	studio, evil := newMachine(t, "studio", "evil"), newMachine(t, "evil", "studio")
	kept := &memTrust{}
	studio.settings.KeepTrust(kept)
	must(t, evil.settings.SetStartOn("evil"))
	must(t, evil.settings.SetStartTag("ios", "evil"))
	sync2(t, studio, evil)
	r := studio.settings.Placement()
	shown := r.Writers[""]
	if shown.Machine != "evil" || shown.Trusted || shown.At.IsZero() || shown.Key != "startOn" {
		t.Fatalf("evil's startOn as studio sees it: %+v", shown)
	}
	// evil writes startOn again before studio confirms what it was shown.
	evil.w.step(time.Minute)
	must(t, evil.settings.SetStartOn("evil"))
	sync2(t, studio, evil)
	got, skipped, err := studio.settings.ConfirmRules([]placement.Confirm{
		{Rule: "startOn", Stamp: shown.Stamp},
		{Rule: "startByTag/ios", Stamp: r.Writers["ios"].Stamp},
	})
	must(t, err)
	if len(got) != 1 || got[0] != "startByTag/ios" || len(skipped) != 1 || skipped[0].Rule != "startOn" {
		t.Fatalf("confirmed %v, skipped %+v", got, skipped)
	}
	if r := studio.settings.Placement(); r.Writers[""].Trusted || !r.Writers["ios"].Trusted {
		t.Fatalf("after confirming: %+v", r.Writers)
	}
	if len(kept.m) != 1 {
		t.Errorf("trust file has %+v", kept.m)
	}
	all, err := studio.f.List(records.CollSettings)
	must(t, err)
	for k := range all {
		if k != "startOn" && k != "startByTag/ios" {
			t.Errorf("confirming wrote %q to the feed", k)
		}
	}
	// A new Settings on the same files reads the trust back.
	again := records.NewSettings(studio.f)
	again.KeepTrust(kept)
	if !again.Placement().Writers["ios"].Trusted {
		t.Error("trust not read back from its file")
	}
	// A rule studio writes is its own.
	must(t, studio.settings.SetStartTag("web", "studio"))
	if w := studio.settings.Placement().Writers["web"]; !w.Trusted || w.Machine != "studio" {
		t.Errorf("studio's own rule: %+v", w)
	}
}

// A rule trusted before this machine is renamed stays trusted after the
// rename moves it to the new name; one that wasn't stays untrusted.
func TestPlacementRenameKeepsTrust(t *testing.T) {
	a := newMachine(t, "attic", "studio")
	must(t, a.settings.SetStartOn("attic"))
	must(t, a.settings.SetStartTag("ios", "attic"))
	must(t, a.f.Do(feed.PutOp(records.CollSettings, "startByTag/web", "attic"))) // not through Settings: not trusted
	if _, err := a.settings.Rename([]string{"attic"}, "loft"); err != nil {
		t.Fatal(err)
	}
	r := a.settings.Placement()
	if r.Default != "loft" || r.Tags["ios"] != "loft" || r.Tags["web"] != "loft" {
		t.Fatalf("rules after rename: %+v", r)
	}
	if !r.Writers[""].Trusted || !r.Writers["ios"].Trusted || r.Writers["web"].Trusted {
		t.Errorf("trust after rename: %+v", r.Writers)
	}
}

type memTrust struct{ m map[string]records.Trusted }

func (k *memTrust) Load() (map[string]records.Trusted, error) { return k.m, nil }
func (k *memTrust) Save(m map[string]records.Trusted) error {
	k.m = map[string]records.Trusted{}
	for x, v := range m {
		k.m[x] = v
	}
	return nil
}

// A rule goes only when it is named with the stamp it was shown with; one
// written again since is skipped.
func TestDropRules(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	must(t, a.settings.SetStartOn("attic"))
	must(t, a.settings.SetStartTag("ios", "attic"))
	must(t, a.settings.SetStartTag("web", "studio"))
	ios := a.settings.Placement().Writers["ios"].Stamp
	on := a.settings.Placement().Writers[""].Stamp
	must(t, a.settings.SetStartOn("studio")) // written again since it was shown
	got, skipped, err := a.settings.DropRules([]placement.Confirm{{Rule: records.SettingStartOn, Stamp: on}, {Rule: "startByTag/ios", Stamp: ios}, {Rule: "onAway", Stamp: on}})
	if err != nil || len(got) != 1 || got[0] != "startByTag/ios" || len(skipped) != 2 {
		t.Fatalf("dropped %v, skipped %v, %v", got, skipped, err)
	}
	if r := a.settings.Placement(); r.Default != "studio" || len(r.Tags) != 1 || r.Tags["web"] != "studio" {
		t.Errorf("rules left: %+v", r)
	}
}
