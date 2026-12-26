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

// A rule another machine set is trusted here once confirmed, until it is
// written again; a confirmation another machine writes in this machine's
// name counts for nothing; a rule this machine set is its own.
func TestPlacementConfirm(t *testing.T) {
	studio, evil := newMachine(t, "studio", "evil"), newMachine(t, "evil", "studio")
	must(t, evil.settings.SetStartOn("evil"))
	must(t, evil.settings.SetStartTag("ios", "evil"))
	sync2(t, studio, evil)
	r := studio.settings.Placement()
	if w := r.Writers[""]; w.Machine != "evil" || w.Trusted || w.At.IsZero() {
		t.Fatalf("evil's startOn as studio sees it: %+v", w)
	}
	// evil forges studio's confirmation of both.
	all, err := evil.f.ListStamped(records.CollSettings)
	must(t, err)
	must(t, evil.f.Do(feed.PutOp(records.CollSettings, "startConfirm/studio/startOn", all["startOn"].Stamp)))
	sync2(t, studio, evil)
	if studio.settings.Placement().Writers[""].Trusted {
		t.Fatal("a confirmation evil wrote in studio's name counted")
	}
	n, err := studio.settings.ConfirmPlacement()
	if err != nil || n != 2 {
		t.Fatalf("confirmed %d, %v; want 2", n, err)
	}
	r = studio.settings.Placement()
	if !r.Writers[""].Trusted || !r.Writers["ios"].Trusted {
		t.Fatalf("confirmed rules not trusted: %+v", r.Writers)
	}
	if n, _ := studio.settings.ConfirmPlacement(); n != 0 {
		t.Errorf("confirmed again: %d", n)
	}
	// evil writes startOn again: it needs confirming again.
	evil.w.step(time.Minute)
	must(t, evil.settings.SetStartOn("evil"))
	sync2(t, studio, evil)
	if studio.settings.Placement().Writers[""].Trusted {
		t.Error("a rule written again after the confirmation is still trusted")
	}
	must(t, studio.settings.SetStartTag("web", "studio"))
	if w := studio.settings.Placement().Writers["web"]; !w.Trusted || w.Machine != "studio" {
		t.Errorf("studio's own rule: %+v", w)
	}
}

// A machine removed from the workspace takes its rules with it.
func TestForgetMachineRules(t *testing.T) {
	a := newMachine(t, "studio", "attic")
	must(t, a.settings.SetStartOn("attic"))
	must(t, a.settings.SetStartTag("ios", "attic"))
	must(t, a.settings.SetStartTag("web", "studio"))
	n, err := records.ForgetMachineRules(a.f, "attic")
	if err != nil || n != 2 {
		t.Fatalf("dropped %d, %v; want 2", n, err)
	}
	if r := a.settings.Placement(); r.Default != "" || len(r.Tags) != 1 || r.Tags["web"] != "studio" {
		t.Errorf("rules left: %+v", r)
	}
}
