package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// A removal that reaches a member between a token join's ServeJoin and its
// join/finish stays: the finish is refused (409), the machine is forgotten
// there, and no record undoes the removal.
func TestRemovalBeforeJoinFinishIsKept(t *testing.T) {
	member, attic, joiner := testManager(t, "studio"), testManager(t, "attic"), testManager(t, "garage")
	linkAs(t, member, attic, access.Admin)
	dir := t.TempDir()
	server, err := member.CA.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	removal, err := attic.removal("garage", pki.Fingerprint(joiner.CA.Cert.Raw))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/v1/ca":
			member.ServeCA(w, r)
		case "/node/v1/join":
			member.ServeJoin(w, r)
		case "/node/v1/join/finish":
			// attic's removal of garage arrives now, before the finish.
			if ch, err := member.takeMember(removal); !ch || err != nil {
				t.Errorf("removal not taken: %v %v", ch, err)
			}
			if !member.isRemoved("garage") {
				t.Error("removal not kept")
			}
			d, ok := member.Devices.ByCertSerial(fmt.Sprintf("%x", r.TLS.PeerCertificates[0].SerialNumber))
			if !ok {
				writeErr(w, http.StatusForbidden, "who?")
				return
			}
			member.ServeJoinFinish(w, r, d)
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{server},
		ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: member.CA.Pool()}
	ts.StartTLS()
	defer ts.Close()

	token := "0123456789abcdef0123456789abcdef0123456789abcdef"
	exp := time.Now().Add(time.Hour)
	member.wmu.Lock()
	f := member.loadIntros()
	f.Issued = append(f.Issued, issued{Hash: tokenHash(token), Name: "garage", CAFingerprint: pki.Fingerprint(joiner.CA.Cert.Raw),
		CA: string(joiner.CA.PEM), By: "attic", Expires: exp})
	_ = member.saveIntros()
	member.wmu.Unlock()
	keyPEM, csrPEM, _ := newKeyAndCSR("garage")
	p := introToken{Name: "studio", CA: string(member.CA.PEM), Addresses: []string{ts.Listener.Addr().String()},
		Token: token, Expires: exp, By: "attic", Key: string(keyPEM), CSR: string(csrPEM)}
	err = joiner.useToken(context.Background(), p)
	var status *statusError
	if !errors.As(err, &status) || status.code != http.StatusConflict {
		t.Fatalf("join: want 409 at join/finish, got %v", err)
	}
	if !member.isRemoved("garage") {
		r, _ := member.listed("garage")
		t.Errorf("the removal by attic was undone by garage's join/finish: studio now lists %+v", r)
	}
	if _, ok := member.Get("garage"); ok {
		t.Error("studio still links garage")
	}
	if _, ok := member.Devices.Get("garage"); ok {
		t.Error("studio still has a device for garage")
	}
	if n := len(member.Waiting("attic")); n != 0 {
		t.Errorf("studio introduces garage to attic anyway: %d calls wait", n)
	}
	// A token join that starts after the removal is refused at once.
	token2 := "fedcba9876543210fedcba9876543210fedcba9876543210"
	member.wmu.Lock()
	f = member.loadIntros()
	f.Issued = append(f.Issued, issued{Hash: tokenHash(token2), Name: "garage", CAFingerprint: pki.Fingerprint(joiner.CA.Cert.Raw),
		CA: string(joiner.CA.PEM), By: "attic", Expires: exp})
	_ = member.saveIntros()
	member.wmu.Unlock()
	_, csrPEM, _ = newKeyAndCSR("garage")
	proof, _ := JoinProof(joiner.CA, token2, "garage", string(csrPEM))
	rec := httptest.NewRecorder()
	member.ServeJoin(rec, httptest.NewRequest("POST", "/node/v1/join", jsonBody(t, joinRequest{Token: token2, Proof: proof,
		Name: "garage", CSR: string(csrPEM), CA: string(joiner.CA.PEM), Port: "7341"})))
	if rec.Code != http.StatusConflict {
		t.Fatalf("a token join after the removal: %d %s", rec.Code, rec.Body)
	}
	if _, ok := member.Devices.Get("garage"); ok {
		t.Error("the refused token join left a device")
	}
}

// A machine that left answers POST /node/v1/removed with its own removal
// only to the machines it was linked with then: not to any name with any
// self-made CA.
func TestRemovedAnswersOnlyMachinesItLeft(t *testing.T) {
	m, attic := testManager(t, "studio"), testManager(t, "attic")
	linkAs(t, m, attic, access.Admin)
	m.ensureSelf()
	if _, err := m.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	stranger := testCA(t, t.TempDir(), "nobody")
	at := time.Now().UnixMilli()
	proof, _ := stranger.Sign(pki.PurposeRemovedAsk, removedStatement("nobody-at-all", "studio", at))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", removedPath, jsonBody(t, removedAsk{Name: "nobody-at-all", CA: string(stranger.PEM), At: at, Proof: proof}))
	m.ServeRemoved(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("an unknown CA got studio's removal: %d %s", rec.Code, rec.Body)
	}
	// attic, linked with studio when it left, gets it, and nothing is audited.
	before, _ := os.ReadFile(m.Audit.Path)
	proof, _ = attic.CA.Sign(pki.PurposeRemovedAsk, removedStatement("attic", "studio", at))
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", removedPath, jsonBody(t, removedAsk{Name: "attic", CA: string(attic.CA.PEM), At: at, Proof: proof}))
	m.ServeRemoved(rec, req)
	var ans struct{ Removal *workspace.Member }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ans) != nil || ans.Removal == nil || ans.Removal.Name != "studio" || !ans.Removal.Removed {
		t.Fatalf("attic asking: %d %s", rec.Code, rec.Body)
	}
	if after, _ := os.ReadFile(m.Audit.Path); string(after) != string(before) {
		t.Errorf("the answer to attic was audited: %s", after[len(before):])
	}
}

func jsonBody(t *testing.T, v any) *bytes.Reader { return bytes.NewReader(mustJSON(v)) }

// A removed machine leaves once, even when the remover's POST
// /node/v1/leave forgot the remover before the removal was applied (two
// machines: nothing is linked any more when applyRemovals runs).
func TestRemovedMachineLeavesOnceAfterTheLeaveCall(t *testing.T) {
	m, studio := testManager(t, "attic"), testManager(t, "studio")
	linkAs(t, m, studio, access.Admin)
	m.ensureSelf()
	var whys []string
	m.OnLeft = func(why string) { whys = append(whys, why) }
	r, err := studio.removal("attic", m.CA.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if ch, err := m.takeMember(r); !ch || err != nil {
		t.Fatalf("removal: %v %v", ch, err)
	}
	if err := m.forget("studio", "left the workspace (told by studio)"); err != nil {
		t.Fatal(err)
	}
	m.applyRemovals(context.Background())
	m.applyRemovals(context.Background())
	if len(whys) != 1 || whys[0] != "removed from the workspace by studio" {
		t.Fatalf("onLeft: %q", whys)
	}
	if log, _ := os.ReadFile(m.Audit.Path); !bytes.Contains(log, []byte(`"action":"removed"`)) {
		t.Errorf("no line in the audit log: %s", log)
	}
}

// A machine linked with nobody that takes a machine in with a code drops
// only its own removal and left.json: the removals of machines it removed
// stay, for those machines to learn of.
func TestLoneInviterDropsOnlyItsOwnRemoval(t *testing.T) {
	joinCellar := func(m *Manager) {
		t.Helper()
		code, _, err := m.Invite()
		if err != nil {
			t.Fatal(err)
		}
		secret, _, _ := parseCode(code)
		newcomer := testManager(t, "cellar")
		_, csrPEM, _ := newKeyAndCSR("cellar")
		rec := httptest.NewRecorder()
		m.ServeJoin(rec, httptest.NewRequest("POST", "/node/v1/join", jsonBody(t, joinRequest{Code: secret, Name: "cellar",
			CSR: string(csrPEM), CA: string(newcomer.CA.PEM), Port: "7341"})))
		if rec.Code != http.StatusOK {
			t.Fatalf("join: %d %s", rec.Code, rec.Body)
		}
	}

	// studio removed both others: alone, with their removals.
	m, attic, garage := testManager(t, "studio"), testManager(t, "attic"), testManager(t, "garage")
	linkAs(t, m, attic, access.Admin)
	linkAs(t, m, garage, access.Admin)
	m.ensureSelf()
	for _, n := range []string{"attic", "garage"} {
		if _, err := m.Remove(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	joinCellar(m)
	if !m.isRemoved("attic") || !m.isRemoved("garage") {
		t.Error("the removals of the machines studio removed went")
	}

	// attic left: its own removal and left.json go when it takes one in.
	a, b := testManager(t, "attic"), testManager(t, "studio")
	linkAs(t, a, b, access.Admin)
	a.ensureSelf()
	if _, err := a.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !a.isRemoved("attic") || !a.hasLeft() {
		t.Fatal("attic didn't keep its own removal when it left")
	}
	joinCellar(a)
	if a.isRemoved("attic") || a.hasLeft() {
		t.Error("attic still keeps its own removal")
	}
}

// introduceAll checks for a removal under the lock its record is written
// with: a machine removed after ServeJoinFinish's check is forgotten, not
// introduced, and the removal stays, for a token join and a code join alike.
func TestIntroduceAllStopsForARemovedMachine(t *testing.T) {
	for _, except := range []string{"attic", ""} {
		m, attic, garage, cellar := testManager(t, "studio"), testManager(t, "attic"), testManager(t, "garage"), testManager(t, "cellar")
		m.Dir = t.TempDir()
		linkAs(t, m, attic, access.Admin)
		linkAs(t, m, cellar, access.Admin)
		linkAs(t, m, garage, access.Admin)
		r, _ := attic.removal("garage", pki.Fingerprint(garage.CA.Cert.Raw))
		if ch, err := m.takeMember(r); !ch || err != nil {
			t.Fatalf("removal: %v %v", ch, err)
		}
		m.introduceAll("garage", except)
		if !m.isRemoved("garage") {
			t.Errorf("except %q: the removal was undone", except)
		}
		if _, ok := m.Get("garage"); ok {
			t.Errorf("except %q: garage is still linked", except)
		}
		if n := len(m.Waiting("cellar")); n != 0 {
			t.Errorf("except %q: garage was introduced to cellar (%d calls)", except, n)
		}
	}
}

// A removal that a fresh join's record replaced while applyRemovals was
// at work isn't acted on: the machine that joined again stays linked. Here
// the record and garage's link land between applyRemovals reading the
// list and acting on it, as a token join from attic's introduction can.
func TestApplyRemovalsSkipsARemovalTakenBack(t *testing.T) {
	member, attic, joiner := testManager(t, "studio"), testManager(t, "attic"), testManager(t, "garage")
	linkAs(t, member, attic, access.Admin)
	fp := pki.Fingerprint(joiner.CA.Cert.Raw)
	removal, err := attic.removal("garage", fp)
	if err != nil {
		t.Fatal(err)
	}
	if ch, err := member.takeMember(removal); !ch || err != nil {
		t.Fatalf("removal not taken: %v %v", ch, err)
	}
	fresh, err := attic.record("garage", string(joiner.CA.PEM), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	member.leaveStop = func(step string) bool {
		if step == "removals read" {
			if ch, err := member.takeMember(fresh); !ch || err != nil {
				t.Errorf("fresh record not taken: %v %v", ch, err)
			}
			linkAs(t, member, joiner, access.Admin)
		}
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // nothing is told over the network
	member.applyRemovals(ctx)
	if _, ok := member.Get("garage"); !ok {
		t.Error("studio forgot garage for a removal its fresh record replaced")
	}
	if member.isRemoved("garage") {
		t.Error("studio lists garage as removed")
	}
}

// A machine another one removed keeps who removed it and when, from the
// removal record it took (and after a restart), for agentctl machines,
// doctor and the Machines page; it goes when the machine joins again. A
// removal from a machine without admin scope here is never taken, so it
// names no one.
func TestRemovedMachineKeepsWhoRemovedIt(t *testing.T) {
	removedByStudio := func() (*Manager, workspace.Member) {
		m, studio := testManager(t, "attic"), testManager(t, "studio")
		linkAs(t, m, studio, access.Admin)
		m.ensureSelf()
		r, err := studio.removal("attic", m.CA.Fingerprint())
		if err != nil {
			t.Fatal(err)
		}
		if ch, err := m.takeMember(r); !ch || err != nil {
			t.Fatalf("removal: %v %v", ch, err)
		}
		m.applyRemovals(context.Background())
		return m, r
	}
	m, r := removedByStudio()
	by, at := m.RemovedBy()
	if by != "studio" || !at.Equal(time.UnixMilli(r.Added.Wall)) {
		t.Fatalf("removed by %q at %v, want studio at %v", by, at, time.UnixMilli(r.Added.Wall))
	}
	m.wmu.Lock()
	m.leftRead = false // read left.json again, as after a restart
	m.wmu.Unlock()
	if by, _ := m.RemovedBy(); by != "studio" {
		t.Errorf("after a restart: removed by %q", by)
	}
	m.wipeMembers() // it joins a workspace with a code
	if by, at := m.RemovedBy(); by != "" || !at.IsZero() {
		t.Errorf("still removed by %q at %v after joining again", by, at)
	}

	// Leave on its own forgets it too, and keeps the rest of left.json
	// (the machines it left still get their answer).
	m, _ = removedByStudio()
	if _, err := m.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if by, _ := m.RemovedBy(); by != "" || !m.hasLeft() {
		t.Errorf("after leave: removed by %q, left.json kept %v", by, m.hasLeft())
	}

	// Its own leave names no one.
	a, b := testManager(t, "attic"), testManager(t, "studio")
	linkAs(t, a, b, access.Admin)
	a.ensureSelf()
	if _, err := a.Leave(context.Background()); err != nil {
		t.Fatal(err)
	}
	if by, _ := a.RemovedBy(); by != "" {
		t.Errorf("left by itself, yet removed by %q", by)
	}

	// A removal written by a machine that may only act here isn't taken.
	c, loft := testManager(t, "attic"), testManager(t, "loft")
	linkAs(t, c, loft, access.Act)
	c.ensureSelf()
	forged, err := loft.removal("attic", c.CA.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.takeMember(forged); err == nil {
		t.Fatal("a removal by a machine without admin scope was taken")
	}
	c.applyRemovals(context.Background())
	if by, _ := c.RemovedBy(); by != "" {
		t.Errorf("removed by %q on a claim it didn't take", by)
	}
}
