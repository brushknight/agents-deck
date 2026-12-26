package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// testManager is a machine with its own folder, CA, devices and audit log.
func testManager(t *testing.T, name string) *Manager {
	t.Helper()
	dir := t.TempDir()
	return &Manager{Name: name, CA: testCA(t, dir, name), Path: filepath.Join(dir, "machines.json"),
		Devices: &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}},
		Audit:   &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
}

// linkAs puts other in m's machines.json and devices, as if they had joined.
func linkAs(t *testing.T, m, other *Manager, scope access.Scope) devices.Device {
	t.Helper()
	fp := pki.Fingerprint(other.CA.Cert.Raw)
	if err := m.put(Machine{Name: other.Name, Address: "192.0.2.1:7341", CA: string(other.CA.PEM), CAFingerprint: fp, Cert: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Devices.AddNode(other.Name, scope, "serial-"+other.Name, "fp", fp); err != nil {
		t.Fatal(err)
	}
	d, _ := m.Devices.Get(other.Name)
	return d
}

// A join with a token whose last step (join/finish) fails keeps the token:
// the next try sends the same request, and the join goes through.
func TestTokenJoinThatDidntFinishIsTriedAgain(t *testing.T) {
	member, joiner := testManager(t, "studio"), testManager(t, "garage")
	dir := t.TempDir()
	server, err := member.CA.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var finishes atomic.Int32
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/v1/ca":
			member.ServeCA(w, r)
		case "/node/v1/join":
			member.ServeJoin(w, r)
		case "/node/v1/join/finish":
			if finishes.Add(1) == 1 {
				writeErr(w, http.StatusServiceUnavailable, "made-up failure")
				return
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
	joiner.wmu.Lock()
	joiner.loadIntros().Pending = append(joiner.loadIntros().Pending, p)
	_ = joiner.saveIntros()
	joiner.wmu.Unlock()

	err = joiner.useToken(context.Background(), p)
	var refused *refusedError
	if err == nil || errors.As(err, &refused) {
		t.Fatalf("the first try: %v (a refusal would end the introduction)", err)
	}
	if j, _ := joiner.Introductions(); len(j) != 1 {
		t.Fatalf("the token wasn't kept after the failed finish: %v", j)
	}
	if err := joiner.useToken(context.Background(), p); err != nil {
		t.Fatalf("the second try: %v", err)
	}
	if x, ok := joiner.Get("studio"); !ok || x.Cert == "" || x.IntroducedBy != "attic" {
		t.Fatalf("garage's entry for studio: %+v", x)
	}
	if x, ok := member.Get("garage"); !ok || x.Cert == "" || x.IntroducedBy != "attic" {
		t.Fatalf("studio's entry for garage: %+v", x)
	}
	if _, e := member.Introductions(); len(e) != 0 {
		t.Fatalf("the token wasn't spent: %v", e)
	}
}

// An introduction refused for its name (another CA linked under it) keeps
// nothing: the record isn't taken.
func TestRefusedIntroductionKeepsNoRecord(t *testing.T) {
	member, introducer := testManager(t, "studio"), testManager(t, "attic")
	from := linkAs(t, member, introducer, access.Admin)
	linkAs(t, member, testManager(t, "garage"), access.Admin) // garage, linked with its CA
	other := testCA(t, t.TempDir(), "garage")                 // another garage
	r, err := introducer.record("garage", string(other.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := member.serveIntroduce(from, mustJSON(introduction{Member: r}))
	if code != http.StatusConflict {
		t.Fatalf("introducing another garage: %d", code)
	}
	for _, x := range member.Members() {
		if x.Name == "garage" {
			t.Fatalf("the refused record was kept: %+v", x)
		}
	}
}

// A token passed on by an introducer is kept at most IntroTokenTTL, and
// once however often it comes.
func TestPassedOnTokenIsBounded(t *testing.T) {
	joiner, introducer := testManager(t, "garage"), testManager(t, "attic")
	from := linkAs(t, joiner, introducer, access.Admin)
	member := testCA(t, t.TempDir(), "studio")
	body := mustJSON(introToken{Name: "studio", CA: string(member.PEM), Addresses: []string{"192.0.2.9:7341"},
		Token: "made-up", Expires: time.Now().Add(10 * 365 * 24 * time.Hour)})
	for range 3 {
		if code, out := joiner.serveIntroduced(from, body); code != http.StatusAccepted {
			t.Fatalf("passed on: %d %v", code, out)
		}
	}
	joiner.wmu.Lock()
	pending := joiner.loadIntros().Pending
	joiner.wmu.Unlock()
	if len(pending) != 1 {
		t.Fatalf("%d tokens kept for one token passed on three times", len(pending))
	}
	if pending[0].Expires.After(time.Now().Add(IntroTokenTTL + time.Minute)) {
		t.Fatalf("kept until %v", pending[0].Expires)
	}
}

// A full member list makes room for a new record: a member not linked here
// goes, never a linked one, and the new record is taken.
func TestFullMemberListMakesRoom(t *testing.T) {
	m := testManager(t, "studio")
	m.ensureSelf()
	for i := range workspace.MaxMembers - 1 {
		if _, err := m.addMember(fmt.Sprintf("old-%02d", i), string(testCA(t, t.TempDir(), "x").PEM), nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(m.Members()); n != workspace.MaxMembers {
		t.Fatalf("%d members", n)
	}
	if _, err := m.addMember("garage", string(testCA(t, t.TempDir(), "garage").PEM), nil, false); err != nil {
		t.Fatalf("a full list refused a record: %v", err)
	}
	names := map[string]bool{}
	for _, x := range m.Members() {
		names[x.Name] = true
	}
	if !names["garage"] || !names["studio"] || names["old-00"] {
		t.Fatalf("after making room: %v", names)
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// A finish the other machine keeps refusing ends the token after a few
// tries; a finish that failed for want of a connection, or a refusal
// before finish, is judged as before.
func TestFinishRefusedAfterAFewTries(t *testing.T) {
	refused := &finishError{fmt.Errorf("joining studio didn't finish: %w", &statusError{code: http.StatusConflict, msg: "no join in progress"})}
	offline := &finishError{errors.New("joining studio didn't finish: connection refused")}
	for fails := 1; fails < maxFinishFails; fails++ {
		if finishRefused(refused, fails) {
			t.Fatalf("given up after %d", fails)
		}
	}
	if !finishRefused(refused, maxFinishFails) {
		t.Fatal("a finish refused every time is tried for good")
	}
	if finishRefused(offline, 10) {
		t.Fatal("a finish without a connection was taken for a refusal")
	}
	if finishRefused(&statusError{code: http.StatusUnauthorized}, 10) {
		t.Fatal("a refusal before finish counted as a finish")
	}
}

// The newest held token goes first; tokens out stay under maxIssued in
// all, the oldest going first.
func TestNewestTokenFirstAndIssuedCapped(t *testing.T) {
	now := time.Now()
	ps := newestFirst([]introToken{{Token: "old", Expires: now}, {Token: "new", Expires: now.Add(time.Hour)}, {Token: "mid", Expires: now.Add(time.Minute)}})
	if ps[0].Token != "new" || ps[1].Token != "mid" || ps[2].Token != "old" {
		t.Fatalf("order: %+v", ps)
	}
	var ts []issued
	for i := range maxIssued + 5 {
		ts = append(ts, issued{Hash: fmt.Sprint(i), Name: fmt.Sprint("m", i)})
		ts = keepNewest(ts, fmt.Sprint("m", i), maxTokensPerName)
	}
	if len(ts) != maxIssued || ts[0].Hash != "5" || ts[len(ts)-1].Hash != fmt.Sprint(maxIssued+4) {
		t.Fatalf("kept %d, from %s to %s", len(ts), ts[0].Hash, ts[len(ts)-1].Hash)
	}
}
