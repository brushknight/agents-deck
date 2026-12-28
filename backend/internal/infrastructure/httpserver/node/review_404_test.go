package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// linkEvil links m with evil as by a code, at a closed port of this test's
// own.
func linkEvil(t *testing.T, m, evil *Manager) {
	t.Helper()
	closed := httptest.NewServer(http.NotFoundHandler())
	addr := closed.Listener.Addr().String()
	closed.Close()
	fp := pki.Fingerprint(evil.CA.Cert.Raw)
	if err := m.put(Machine{Name: "evil", Address: addr, CA: string(evil.CA.PEM), CAFingerprint: fp, Cert: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Devices.AddNode("evil", access.Admin, "serial-evil", "fp", fp); err != nil {
		t.Fatal(err)
	}
}

// sentTo is the body of the one call with path that waits in m's outbox
// for to.
func sentTo(t *testing.T, m *Manager, to, path string) []byte {
	t.Helper()
	var found []machines.Call
	for _, c := range m.Waiting(to) {
		if c.Path == path {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s's outbox for %s: %d calls to %s, want 1", m.Name, to, len(found), path)
	}
	return found[0].Body
}

// passesOn has member, linked with next, introduce puppet to it as step 5
// does (introduceAll, from its outbox), and puppet join next with the
// token. It returns the introduction as it was sent.
func passesOn(t *testing.T, member, next, puppet *Manager, except string) introduction {
	t.Helper()
	linkAs(t, member, next, access.Admin)
	from := linkAs(t, next, member, access.Admin)
	member.introduceAll("puppet", except)
	body := sentTo(t, member, next.Name, introducePath)
	var in introduction
	if err := json.Unmarshal(body, &in); err != nil {
		t.Fatal(err)
	}
	code, out := next.serveIntroduce(from, body)
	ans, ok := out.(introAnswer)
	if code != http.StatusOK || !ok || ans.Token == "" {
		t.Fatalf("%s's introduction to %s: %d %v", member.Name, next.Name, code, out)
	}
	if w := puppetJoins(t, next, puppet, ans.Token); w.Code != http.StatusOK {
		t.Fatalf("puppet's join on %s: %d %s", next.Name, w.Code, w.Body)
	}
	return in
}

func mustBeHeld(t *testing.T, m *Manager, name, because string) {
	t.Helper()
	x, _ := m.Get(name)
	d, _ := m.Devices.Get(name)
	if x.Held == nil || x.Held.Because != because || !d.Revoked || d.Scope != access.View || d.Active() {
		t.Fatalf("%s: %s not held because of %s: held=%+v, device scope=%s revoked=%v active=%v",
			m.Name, name, because, x.Held, d.Scope, d.Revoked, d.Active())
	}
}

// Was the review's proof (#404) that the puppet escapes the hold through
// step 5: it joins studio with evil's token, studio introduces it on to
// garage with its own record, and on garage the introducer is studio, the
// honest member. Now studio's introduction says who first brought the
// puppet in (its origin), garage keeps that with the token, and removing
// evil holds the puppet on garage too.
func TestReview404PuppetEscapesHoldThroughStep5(t *testing.T) {
	// studio: puppet joined it with evil's token (IntroducedBy evil).
	studio, evil, puppet := evilAndPuppet(t)

	// garage: linked with studio and evil, as by codes.
	garage := testManager(t, "garage")
	garage.Dir = t.TempDir()
	linkEvil(t, garage, evil)

	// Step 5: studio, now linked with puppet, introduces it to garage.
	in := passesOn(t, studio, garage, puppet, "evil")
	if in.Member.AddedBy != "studio" || in.Origin != "evil" || len(in.OriginProof) == 0 {
		t.Fatalf("studio's introduction: by %q, origin %q, proof %d bytes", in.Member.AddedBy, in.Origin, len(in.OriginProof))
	}
	if x, _ := garage.Get("puppet"); x.IntroducedBy != "studio" || x.Origin != "evil" {
		t.Fatalf("garage: puppet introduced by %q, origin %q", x.IntroducedBy, x.Origin)
	}

	// evil is removed; both members apply it.
	removeEvil(t, studio)
	removeEvil(t, garage)
	mustBeHeld(t, studio, "puppet", "evil")
	mustBeHeld(t, garage, "puppet", "evil")
}

// The chain goes on: garage passes the puppet on to attic, with the origin
// it was given, not studio (who introduced it to garage). So a member two
// steps away from evil holds it too, also when it only hears of the
// removal from another member.
func TestOriginTravelsDownTheChain(t *testing.T) {
	studio, evil, puppet := evilAndPuppet(t)
	garage, attic := testManager(t, "garage"), testManager(t, "attic")
	garage.Dir, attic.Dir = t.TempDir(), t.TempDir()
	passesOn(t, studio, garage, puppet, "evil")
	in := passesOn(t, garage, attic, puppet, "studio")
	if in.Member.AddedBy != "garage" || in.Origin != "evil" {
		t.Fatalf("garage's introduction: by %q, origin %q", in.Member.AddedBy, in.Origin)
	}
	if x, _ := attic.Get("puppet"); x.IntroducedBy != "garage" || x.Origin != "evil" {
		t.Fatalf("attic: puppet introduced by %q, origin %q", x.IntroducedBy, x.Origin)
	}
	// attic was never linked with evil: it takes garage's removal of it.
	r, err := garage.removal("evil", pki.Fingerprint(evil.CA.Cert.Raw))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := attic.takeMember(r); err != nil || !ok {
		t.Fatalf("attic didn't take garage's removal of evil: %v %v", ok, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	attic.applyRemovals(ctx)
	mustBeHeld(t, attic, "puppet", "evil")
}

// The origin is the introducer's signed word: one with no signature, with
// another CA's, or signed for another machine is refused, and nothing is
// kept. The join itself has no say in it: the member keeps the origin with
// the token it gave.
func TestOriginNeedsTheIntroducersSignature(t *testing.T) {
	studio, garage, puppet, other := testManager(t, "studio"), testManager(t, "garage"), testManager(t, "puppet"), testManager(t, "cellar")
	from := linkAs(t, garage, studio, access.Admin)
	rec, err := studio.record("puppet", string(puppet.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	fp := rec.CAFingerprint
	good := studio.signOrigin("puppet", fp, "evil")
	for name, in := range map[string]introduction{
		"no signature":        {Member: rec, Origin: "evil"},
		"another CA's":        {Member: rec, Origin: "evil", OriginProof: mustSign(t, other, originStatement("studio", "puppet", fp, "evil"))},
		"for another origin":  {Member: rec, Origin: "attic", OriginProof: good},
		"for another machine": {Member: rec, Origin: "evil", OriginProof: studio.signOrigin("loft", fp, "evil")},
		"for another CA":      {Member: rec, Origin: "evil", OriginProof: studio.signOrigin("puppet", "sha256:00", "evil")},
		"not a name":          {Member: rec, Origin: "Evil One", OriginProof: mustSign(t, studio, originStatement("studio", "puppet", fp, "Evil One"))},
	} {
		body, _ := json.Marshal(in)
		if code, out := garage.serveIntroduce(from, body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if _, expecting := garage.Introductions(); len(expecting) != 0 {
		t.Fatalf("a refused introduction left a token: %+v", expecting)
	}
	body, _ := json.Marshal(introduction{Member: rec, Origin: "evil", OriginProof: good})
	code, out := garage.serveIntroduce(from, body)
	ans, ok := out.(introAnswer)
	if code != http.StatusOK || !ok || ans.Token == "" {
		t.Fatalf("a signed origin: %d %v", code, out)
	}
	if w := puppetJoins(t, garage, puppet, ans.Token); w.Code != http.StatusOK {
		t.Fatalf("puppet's join: %d %s", w.Code, w.Body)
	}
	if x, _ := garage.Get("puppet"); x.IntroducedBy != "studio" || x.Origin != "evil" {
		t.Fatalf("garage: puppet introduced by %q, origin %q", x.IntroducedBy, x.Origin)
	}
}

func mustSign(t *testing.T, m *Manager, msg []byte) []byte {
	t.Helper()
	sig, err := m.CA.Sign(pki.PurposeIntroOrigin, msg)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// After a confirm on a member, the machine is there on that member's own
// word: what it passes on carries no origin, so a member that links with
// the machine through it later doesn't hold it for evil.
func TestAConfirmClearsTheOriginThere(t *testing.T) {
	studio, _, puppet := evilAndPuppet(t)
	removeEvil(t, studio)
	if _, err := studio.Confirm("puppet"); err != nil {
		t.Fatal(err)
	}
	garage := testManager(t, "garage")
	garage.Dir = t.TempDir()
	in := passesOn(t, studio, garage, puppet, "")
	if in.Origin != "" || len(in.OriginProof) != 0 {
		t.Fatalf("studio's introduction after its confirm: origin %q", in.Origin)
	}
	if x, _ := garage.Get("puppet"); x.IntroducedBy != "studio" || x.Origin != "" {
		t.Fatalf("garage: puppet introduced by %q, origin %q", x.IntroducedBy, x.Origin)
	}
}

// A member that removed evil already takes nothing on evil's word any
// more: an introduction that names evil as the origin is refused, and so
// is a join with a token given before the removal.
func TestAnOriginRemovedAlreadyBringsNobodyIn(t *testing.T) {
	studio, evil, puppet := evilAndPuppet(t)
	garage := testManager(t, "garage")
	garage.Dir = t.TempDir()
	linkEvil(t, garage, evil)
	linkAs(t, studio, garage, access.Admin)
	from := linkAs(t, garage, studio, access.Admin)
	studio.introduceAll("puppet", "evil")
	body := sentTo(t, studio, "garage", introducePath)

	// A token given before the removal: gone with it.
	code, out := garage.serveIntroduce(from, body)
	ans, ok := out.(introAnswer)
	if code != http.StatusOK || !ok || ans.Token == "" {
		t.Fatalf("studio's introduction: %d %v", code, out)
	}
	removeEvil(t, garage)
	if w := puppetJoins(t, garage, puppet, ans.Token); w.Code != http.StatusUnauthorized {
		t.Fatalf("a join with a token from before evil's removal: %d %s", w.Code, w.Body)
	}
	// The introduction sent again after it: refused.
	code, out = garage.serveIntroduce(from, body)
	if e, _ := out.(error); code != http.StatusConflict || e == nil || !strings.Contains(e.Error(), "evil") {
		t.Fatalf("an introduction with a removed origin: %d %v", code, out)
	}
	if _, ok := garage.Get("puppet"); ok {
		t.Fatal("puppet is linked with garage")
	}
}

// The other direction (steps 3 and 4): a machine that joins studio with a
// code links with the members studio knows, on studio's word. The token
// studio passes it for puppet says evil first brought puppet in, so the
// new machine doesn't take it once evil is removed, and forgets a token it
// holds.
func TestANewMemberLearnsTheOriginOfTheOnesBeforeIt(t *testing.T) {
	studio, evil, _ := evilAndPuppet(t)
	loft := testManager(t, "loft")
	loft.Dir = t.TempDir()
	linkAs(t, studio, loft, access.Admin)
	from := linkAs(t, loft, studio, access.Admin)

	// studio introduced loft to puppet, and passes puppet's token on.
	rec, err := studio.record("loft", string(loft.CA.PEM), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	intro, _ := json.Marshal(introduction{Member: rec})
	answer, _ := json.Marshal(introAnswer{Token: "a-token-from-puppet", Expires: time.Now().Add(time.Hour)})
	if !studio.introduced("puppet", machines.Call{Path: introducePath, Body: intro}, machines.Answer{Code: http.StatusOK, Body: answer}) {
		t.Fatal("the token wasn't passed on")
	}
	body := sentTo(t, studio, "loft", introducedPath)
	var tok introToken
	if err := json.Unmarshal(body, &tok); err != nil || tok.Origin != "evil" || len(tok.OriginProof) == 0 {
		t.Fatalf("the token studio passes on: origin %q, proof %d bytes, %v", tok.Origin, len(tok.OriginProof), err)
	}

	// An origin studio didn't sign is refused.
	forged := tok
	forged.Origin, forged.Token = "attic", "another-token"
	fb, _ := json.Marshal(forged)
	if code, out := loft.serveIntroduced(from, fb); code != http.StatusBadRequest {
		t.Fatalf("a token with an unsigned origin: %d %v", code, out)
	}
	if code, out := loft.serveIntroduced(from, body); code != http.StatusAccepted {
		t.Fatalf("the token: %d %v", code, out)
	}
	loft.wmu.Lock()
	pending := append([]introToken(nil), loft.loadIntros().Pending...)
	loft.wmu.Unlock()
	if len(pending) != 1 || pending[0].Origin != "evil" || pending[0].By != "studio" {
		t.Fatalf("loft's tokens: %+v", pending)
	}

	// loft hears of evil's removal from studio: the token goes, and one
	// that comes after it is refused.
	r, err := studio.removal("evil", pki.Fingerprint(evil.CA.Cert.Raw))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := loft.takeMember(r); err != nil || !ok {
		t.Fatalf("loft didn't take studio's removal of evil: %v %v", ok, err)
	}
	if joining, _ := loft.Introductions(); len(joining) != 0 {
		t.Fatalf("loft still joins on evil's word: %+v", joining)
	}
	if code, out := loft.serveIntroduced(from, body); code != http.StatusConflict {
		t.Fatalf("a token with a removed origin: %d %v", code, out)
	}
	var refused *refusedError
	if err := loft.useToken(context.Background(), pending[0]); !errors.As(err, &refused) {
		t.Fatalf("a held token with a removed origin: %v", err)
	}
}

// Was the review's proof (#404, low) that confirm undoes an earlier
// revoke. A machine an admin revoked here by hand before evil was removed
// is held like any other, and a confirm ends the hold but leaves it
// revoked, and says so.
func TestReview404ConfirmUndoesAnEarlierRevoke(t *testing.T) {
	studio, _, _ := evilAndPuppet(t)
	if err := studio.Devices.Revoke("puppet"); err != nil {
		t.Fatal(err)
	}
	removeEvil(t, studio)
	if x, _ := studio.Get("puppet"); x.Held == nil || !x.Held.WasRevoked || x.Held.Scope != devices.NodeJoinScope {
		t.Fatalf("held: %+v", x.Held)
	}
	revoked, err := studio.Confirm("puppet")
	if err != nil {
		t.Fatal(err)
	}
	if !revoked {
		t.Error("confirm doesn't say the machine stays revoked")
	}
	d, _ := studio.Devices.Get("puppet")
	if !d.Revoked || d.Active() {
		t.Errorf("confirm reinstated a device revoked by hand before the hold: %+v", d)
	}
	if d.Scope != devices.NodeJoinScope {
		t.Errorf("scope after confirm: %s", d.Scope)
	}
	if x, _ := studio.Get("puppet"); x.Held != nil || x.IntroducedBy != "" {
		t.Errorf("still held after confirm: %+v", x)
	}
	studio.heldAgain()
	if d, _ := studio.Devices.Get("puppet"); !d.Revoked {
		t.Error("the next turn reinstated it")
	}
}
