package node

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// evilAndPuppet links evil with studio, then has evil introduce puppet (a
// second identity it holds the keys of), and puppet join studio with the
// token. It returns studio and puppet.
func evilAndPuppet(t *testing.T) (studio, evil, puppet *Manager) {
	t.Helper()
	studio, evil, puppet = testManager(t, "studio"), testManager(t, "evil"), testManager(t, "puppet")
	studio.Dir = t.TempDir()
	// evil's address is a closed port of this test's own.
	closed := httptest.NewServer(http.NotFoundHandler())
	addr := closed.Listener.Addr().String()
	closed.Close()
	fp := pki.Fingerprint(evil.CA.Cert.Raw)
	if err := studio.put(Machine{Name: "evil", Address: addr, CA: string(evil.CA.PEM), CAFingerprint: fp, Cert: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := studio.Devices.AddNode("evil", access.Admin, "serial-evil", "fp", fp); err != nil {
		t.Fatal(err)
	}
	from, _ := studio.Devices.Get("evil")
	rec, err := evil.record("puppet", string(puppet.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: rec})
	code, out := studio.serveIntroduce(from, body)
	ans, ok := out.(introAnswer)
	if code != http.StatusOK || !ok || ans.Token == "" {
		t.Fatalf("introduce: %d %v", code, out)
	}
	if w := puppetJoins(t, studio, puppet, ans.Token); w.Code != http.StatusOK {
		t.Fatalf("puppet's join: %d %s", w.Code, w.Body)
	}
	return studio, evil, puppet
}

func puppetJoins(t *testing.T, studio, puppet *Manager, token string) *httptest.ResponseRecorder {
	t.Helper()
	_, csrPEM, _ := newKeyAndCSR("puppet")
	proof, err := puppet.CA.Sign(pki.PurposeJoinToken, tokenStatement(token, "puppet", string(csrPEM), string(puppet.CA.PEM)))
	if err != nil {
		t.Fatal(err)
	}
	jb, _ := json.Marshal(joinRequest{Token: token, Proof: proof, Name: "puppet", CSR: string(csrPEM), CA: string(puppet.CA.PEM)})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/node/v1/join", bytes.NewReader(jb))
	r.RemoteAddr = "192.0.2.9:40000"
	studio.ServeJoin(w, r)
	return w
}

func removeEvil(t *testing.T, studio *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := studio.Remove(ctx, "evil"); err != nil {
		t.Fatalf("remove: %v", err)
	}
}

// Was the review's proof (S-04) that a machine a removed machine introduced
// stays with admin scope. Now it is held: still listed, never removed by
// itself, but cut off here (revoked, scope view), and this machine stops
// calling it, until an admin here confirms it.
func TestRemovedMachinesIntroductionIsHeld(t *testing.T) {
	studio, _, _ := evilAndPuppet(t)
	removeEvil(t, studio)
	if _, ok := studio.Devices.Get("evil"); ok {
		t.Fatal("evil is still a device")
	}
	d, ok := studio.Devices.Get("puppet")
	if !ok || d.Kind != devices.Node {
		t.Fatalf("puppet's device went (it must stay, held): %+v %v", d, ok)
	}
	if !d.Revoked || d.Scope != access.View || d.Active() {
		t.Fatalf("puppet still gets in after evil was removed: %+v", d)
	}
	x, ok := studio.Get("puppet")
	if !ok || x.Held == nil || x.Held.Because != "evil" || x.Held.Scope != devices.NodeJoinScope {
		t.Fatalf("puppet in machines.json: %+v %v", x, ok)
	}
	if _, err := studio.Client(x); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatalf("studio still calls puppet: %v", err)
	}
	if h := studio.HeldMachines(); len(h) != 1 || h["puppet"].Because != "evil" {
		t.Fatalf("held: %+v", h)
	}
	if f := studio.WorkspaceFacts(); len(f.Peers) != 1 || f.Peers[0].HeldBecause != "evil" {
		t.Fatalf("workspace facts: %+v", f.Peers)
	}
}

// Confirm gives it back what it had, and it is there on this machine's
// word from then on: a later removal of anyone doesn't hold it again.
func TestConfirmLetsAHeldMachineBack(t *testing.T) {
	studio, _, _ := evilAndPuppet(t)
	removeEvil(t, studio)
	if revoked, err := studio.Confirm("puppet"); err != nil || revoked {
		t.Fatalf("confirm: revoked=%v %v", revoked, err)
	}
	d, _ := studio.Devices.Get("puppet")
	if d.Revoked || d.Scope != devices.NodeJoinScope || !d.Active() {
		t.Fatalf("puppet after confirm: %+v", d)
	}
	x, _ := studio.Get("puppet")
	if x.Held != nil || x.IntroducedBy != "" || x.Origin != "" {
		t.Fatalf("puppet in machines.json after confirm: %+v", x)
	}
	if got := studio.holdIntroducedBy("evil"); len(got) != 0 {
		t.Fatalf("held again after confirm: %v", got)
	}
	studio.heldAgain()
	if d, _ := studio.Devices.Get("puppet"); d.Revoked {
		t.Fatal("cut off again after confirm")
	}
	if _, err := studio.Confirm("puppet"); err == nil {
		t.Fatal("confirmed a machine that isn't held")
	}
}

// A hold a stop interrupted (the entry says held, the device still gets
// in) is finished on the next turn.
func TestHeldAgainFinishesAnInterruptedHold(t *testing.T) {
	studio, _, _ := evilAndPuppet(t)
	removeEvil(t, studio)
	_ = studio.Devices.Reinstate("puppet")
	_ = studio.Devices.SetScope("puppet", access.Admin)
	studio.heldAgain()
	if d, _ := studio.Devices.Get("puppet"); !d.Revoked || d.Scope != access.View {
		t.Fatalf("not cut off again: %+v", d)
	}
}

// A machine that joined here with a code is never held: a person here made
// the code. Nor is a machine another member took in itself and introduced.
// A machine another member passed on is held when the member that first
// brought it in (its origin) is the one removed.
func TestOnlyTheRemovedMachinesIntroductionsAreHeld(t *testing.T) {
	studio, _, _ := evilAndPuppet(t)
	other := testManager(t, "garage")
	linkAs(t, studio, other, access.Admin) // linked as by a code
	for _, x := range []Machine{
		{Name: "attic", IntroducedBy: "garage"},                  // garage took it in with a code
		{Name: "loft", IntroducedBy: "garage", Origin: "cellar"}, // garage passed on another member's introduction
		{Name: "shed", IntroducedBy: "garage", Origin: "evil"},   // garage passed on evil's
	} {
		x.Address, x.CA, x.CAFingerprint, x.Cert = "192.0.2.7:7341", "x", "fp-"+x.Name, "x"
		if err := studio.put(x); err != nil {
			t.Fatal(err)
		}
		if err := studio.Devices.AddNode(x.Name, access.Admin, "serial-"+x.Name, "fp", "fp-"+x.Name); err != nil {
			t.Fatal(err)
		}
	}
	removeEvil(t, studio)
	for _, name := range []string{"garage", "attic", "loft"} {
		if d, _ := studio.Devices.Get(name); d.Revoked || d.Scope != access.Admin {
			t.Fatalf("%s was cut off for evil's removal: %+v", name, d)
		}
		if x, _ := studio.Get(name); x.Held != nil {
			t.Fatalf("%s held: %+v", name, x.Held)
		}
	}
	for _, name := range []string{"puppet", "shed"} {
		d, _ := studio.Devices.Get(name)
		if x, _ := studio.Get(name); x.Held == nil || x.Held.Because != "evil" || !d.Revoked || d.Scope != access.View {
			t.Fatalf("%s not held after evil's removal: %+v, device %+v", name, x.Held, d)
		}
	}
}

// While it is held, another member's introduction doesn't let it back. A
// join with a code made here ends the hold.
func TestAHeldMachineComesBackOnlyOnThisMachinesWord(t *testing.T) {
	studio, _, puppet := evilAndPuppet(t)
	removeEvil(t, studio)
	if !studio.isHeld("puppet") {
		t.Fatal("puppet not held")
	}
	// garage, a member that stays, introduces puppet again.
	garage := testManager(t, "garage")
	from := linkAs(t, studio, garage, access.Admin)
	rec, err := garage.record("puppet", string(puppet.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: rec})
	// studio knows puppet already, so it gives no token; a token from
	// before (an introduction still joining) is refused in ServeJoin.
	if code, out := studio.serveIntroduce(from, body); code != http.StatusOK {
		t.Fatalf("garage's introduction: %d %v", code, out)
	} else if ans, ok := out.(introAnswer); ok && ans.Token != "" {
		if w := puppetJoins(t, studio, puppet, ans.Token); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "held") {
			t.Fatalf("a token join while held: %d %s", w.Code, w.Body)
		}
	}
	if !studio.isHeld("puppet") {
		t.Fatal("a token join ended the hold")
	}
	studio.releaseForCode("puppet")
	if studio.isHeld("puppet") {
		t.Fatal("a code join didn't end the hold")
	}
	if d, _ := studio.Devices.Get("puppet"); d.Scope != devices.NodeJoinScope {
		t.Fatalf("scope after a code join: %s", d.Scope)
	}
}

// A removal this machine takes from another member holds the removed
// machine's introductions here too, when it applies it (applyRemovals).
func TestARemovalFromAnotherMemberHoldsToo(t *testing.T) {
	studio, evil, _ := evilAndPuppet(t)
	garage := testManager(t, "garage")
	linkAs(t, studio, garage, access.Admin)
	r, err := garage.removal("evil", pki.Fingerprint(evil.CA.Cert.Raw))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := studio.takeMember(r); err != nil || !ok {
		t.Fatalf("studio didn't take garage's removal of evil: %v %v", ok, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	studio.applyRemovals(ctx)
	if _, ok := studio.Get("evil"); ok {
		t.Fatal("evil not forgotten")
	}
	if x, _ := studio.Get("puppet"); x.Held == nil || x.Held.Because != "evil" {
		t.Fatalf("puppet not held after garage's removal of evil: %+v", x)
	}
	if d, _ := studio.Devices.Get("puppet"); !d.Revoked {
		t.Fatalf("puppet's device: %+v", d)
	}
}
