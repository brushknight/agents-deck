package server

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// rules sets the workspace's placement rules on d, as the shared feed
// would hand them (unchecked: Clean runs where they are read, in records).
func rules(d *deck, r placement.Rules) {
	d.s.Placement = func() placement.Rules {
		return r.Clean(func(t string) bool { return t != "" && !strings.ContainsAny(t, " /") })
	}
}

// harbor has a folder on studio and on attic, and the tag ios. studio's
// test server can't start agents (501): a start that stays on studio
// answers that, one that goes to attic starts there.
func placedPair(t *testing.T) (a, b *deck, ra, rb *relay, book *fakeBook) {
	a, b, ra, rb, _ = startPair(t)
	a.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Tags: []string{"web", "ios"},
		Folders: []string{"/work/harbor"}, Elsewhere: []controller.MachineFolder{{Machine: "attic", Folder: "/work/harbor"}}}}}
	book = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"}}}}
	b.s.Projects = book
	return
}

// The rules pick the machine, and the answer says why: no rule keeps it
// on the machine asked (it has a folder), the workspace's default or a
// tag sends it to attic, a machine named in the start wins over both.
func TestPlacementRules(t *testing.T) {
	a, b, _, _, book := placedPair(t)
	if code, r := startOn(t, a, `{"project": "harbor"}`); code != http.StatusNotImplemented {
		t.Fatalf("no rules: %d %+v (want it here)", code, r)
	}
	rules(a, placement.Rules{Default: "attic"})
	w := post(t, a.s.UnixHandler(nil), "/v1/agents", `{"project": "harbor"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"machine":"attic"`) ||
		!strings.Contains(w.Body.String(), `"why":"the workspace's new agents start on attic"`) {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
	rules(a, placement.Rules{Tags: map[string]string{"ios": "attic"}})
	w = post(t, a.s.UnixHandler(nil), "/v1/agents", `{"project": "harbor"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"why":"tag ios of harbor goes to attic"`) {
		t.Fatalf("tag: %d %s", w.Code, w.Body)
	}
	if code, r := startOn(t, a, `{"project": "harbor", "machine": "studio"}`); code != http.StatusNotImplemented {
		t.Fatalf("named: %d %+v", code, r)
	}
	if len(book.started) != 2 {
		t.Fatalf("attic started %d", len(book.started))
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), "(tag ios of harbor goes to attic)") {
		t.Errorf("studio's audit doesn't say why:\n%s", log)
	}
	// A plain folder start is never moved by the rules.
	rules(a, placement.Rules{Default: "attic"})
	if code, r := startOn(t, a, `{"folder": "/work/scratch"}`); code != http.StatusNotImplemented {
		t.Fatalf("folder: %d %+v", code, r)
	}
	_ = b
}

// Rules written by another machine are checked where they are read: one
// naming a machine the workspace doesn't have, or a strange name, never
// matches, and the start stays on the usual order.
func TestPlacementHostileRules(t *testing.T) {
	a, _, _, _, book := placedPair(t)
	for _, r := range []placement.Rules{
		{Default: "nowhere"},
		{Default: "../../etc"},
		{Default: "attic\x1b]52;c;x\a"},
		{Tags: map[string]string{"ios": "192.0.2.7:7341"}},
		{Tags: map[string]string{"ios": "/work/elsewhere"}},
	} {
		rules(a, r)
		if code, ans := startOn(t, a, `{"project": "harbor"}`); code != http.StatusNotImplemented {
			t.Errorf("%+v: %d %+v (want it here)", r, code, ans)
		}
	}
	if len(book.started) != 0 {
		t.Fatalf("attic started %+v", book.started)
	}
}

// The default machine out of reach: the start goes where it can, and
// says so; a start another machine sent runs where it was sent, whatever
// that machine's own rules say.
func TestPlacementAwayAndNeverGoesOn(t *testing.T) {
	a, b, ra, rb, book := placedPair(t)
	// attic's rules send harbor's agents to studio: a start studio sends
	// to attic still starts on attic.
	rules(b, placement.Rules{Default: "studio"})
	b.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"},
		Elsewhere: []controller.MachineFolder{{Machine: "studio", Folder: "/work/harbor"}}}}}
	book = b.s.Projects.(*fakeBook)
	if code, r := startOn(t, a, `{"project": "harbor", "machine": "attic"}`); code != http.StatusAccepted || r.Machine != "attic" {
		t.Fatalf("sent to attic: %d %+v", code, r)
	}
	if len(book.started) != 1 {
		t.Fatalf("attic started %+v", book.started)
	}
	rules(a, placement.Rules{Default: "attic"})
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") })
	if code, r := startOn(t, a, `{"project": "harbor"}`); code != http.StatusNotImplemented {
		t.Fatalf("default away: %d %+v (want it here)", code, r)
	}
}

// Three machines: with no rule, a project with folders on attic and
// cellar (none here) starts on the one with fewer agents running, as
// studio knows them, and says so.
func TestPlacementFewestAgents(t *testing.T) {
	fast(t)
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	c := newDeck(t, "cellar")
	for _, d := range []*deck{a, b, c} {
		d.s.Node.Dir = d.dir // before the joins: an introduction waits in its outbox
	}
	for _, d := range []*deck{b, c} {
		code, _, _ := a.s.Node.Invite()
		if _, err := d.s.Node.Join(context.Background(), a.addr, code); err != nil {
			t.Fatal(err)
		}
		ctl := &startCtl{actCtl: actCtl{mcpCtl: mcpCtl{st: d.s.Store}}}
		d.s.Ctl = ctl
		d.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"}}}}
	}
	for _, id := range []string{"k1a2b3", "k4c5d6"} {
		b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Title: "busy", Tool: "claude", Status: model.Running}})
	}
	for _, d := range []*deck{a, b, c} {
		runNode(t, d)
	}
	waitFor(t, "all online", 3*time.Second, func() bool { return reachable(a, "attic") && reachable(a, "cellar") })
	waitFor(t, "attic's agents on studio", 3*time.Second, func() bool { _, ok := remote(a, "k1a2b3"); _, ok2 := remote(a, "k4c5d6"); return ok && ok2 })
	a.s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor",
		Elsewhere: []controller.MachineFolder{{Machine: "attic", Folder: "/work/harbor"}, {Machine: "cellar", Folder: "/work/harbor"}}}}}
	w := post(t, a.s.UnixHandler(nil), "/v1/agents", `{"project": "harbor"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"machine":"cellar"`) ||
		!strings.Contains(w.Body.String(), "cellar has a folder of harbor and the fewest agents running (0)") {
		t.Fatalf("fewest: %d %s", w.Code, w.Body)
	}
	// A tag rule wins over the count.
	rules(a, placement.Rules{Tags: map[string]string{"api": "attic"}})
	a.s.Projects.(*fakeBook).list[0].Tags = []string{"api"}
	w = post(t, a.s.UnixHandler(nil), "/v1/agents", `{"project": "harbor"}`)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"machine":"attic"`) {
		t.Fatalf("tag: %d %s", w.Code, w.Body)
	}
}

// A rule attic set for itself, that studio didn't confirm, leaves a
// start of a project with a folder on studio there; confirmed, it sends
// it to attic and the answer names who set the rule.
func TestPlacementPeerRuleNeedsConfirming(t *testing.T) {
	a, _, _, _, book := placedPair(t)
	at := time.Now()
	rules(a, placement.Rules{Default: "attic", Writers: map[string]placement.Writer{"": {Machine: "attic", At: at}}})
	if code, r := startOn(t, a, `{"project": "harbor"}`); code != http.StatusNotImplemented {
		t.Fatalf("unconfirmed: %d %+v (want it here)", code, r)
	}
	rules(a, placement.Rules{Default: "attic", Writers: map[string]placement.Writer{"": {Machine: "attic", At: at, Trusted: true}}})
	w := post(t, a.s.UnixHandler(nil), "/v1/agents", `{"project": "harbor"}`)
	want := "the workspace's new agents start on attic (written as attic at " + at.Local().Format("15:04") + ", trusted here)"
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), want) {
		t.Fatalf("confirmed: %d %s", w.Code, w.Body)
	}
	if len(book.started) != 1 {
		t.Fatalf("attic started %+v", book.started)
	}
}
