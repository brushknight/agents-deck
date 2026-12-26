package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The attacks from the P3 review, each refused now.

// A token given while a name was free can't replace a machine linked under
// that name since: another machine called garage joins studio with a code
// (which spends every token for the name), and the first garage's token
// join is refused. The linked garage keeps its place and its certificate
// keeps working. A third garage, with a code, gets 409 too.
func TestReviewTokenReplacesLinkedMachine(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)
	a.run(t)
	b.run(t)
	join(t, b, c, b.addr) // garage (CA1) joins attic; studio issues a token for garage/CA1
	waitFor(t, "garage holding a token for studio", 10*time.Second, func() bool {
		tok, _ := pendingToken(t, c, "studio")
		return tok != ""
	})
	g2 := decks(t, "garage")[0] // another machine called garage, its own CA
	join(t, a, g2, a.addr)      // joins studio directly with studio's code
	if !linked(t, a, g2) {
		t.Fatal("g2 not linked with studio")
	}
	g2fp := pki.Fingerprint(g2.s.CA.Cert.Raw)
	c.run(t) // garage (CA1) uses the old token
	waitFor(t, "garage (CA1) giving up its token", 10*time.Second, func() bool {
		tok, _ := pendingToken(t, c, "studio")
		return tok == ""
	})
	if x, _ := a.s.Node.Get("garage"); x.CAFingerprint != g2fp {
		t.Fatal("studio's linked garage was replaced by a token join")
	}
	if code := g2.hello(t, a, nil); code != http.StatusOK {
		t.Fatalf("the linked garage's certificate stopped working: %d", code)
	}
	if _, ok := c.s.Node.Get("studio"); ok {
		t.Fatal("garage (CA1) is linked with studio")
	}

	g3 := decks(t, "garage")[0]
	code, _, _ := a.s.Node.Invite()
	if _, err := g3.s.Node.Join(context.Background(), a.addr, code); err == nil || !strings.Contains(err.Error(), "another CA") {
		t.Fatalf("a third garage with a code: %v", err)
	}
	if x, _ := a.s.Node.Get("garage"); x.CAFingerprint != g2fp {
		t.Fatal("studio's linked garage was replaced by a code join")
	}
}

// bogusRecords are n records attic signs about machines nobody introduced,
// dated far ahead.
func bogusRecords(b *deck, n int) []workspace.Member {
	var recs []workspace.Member
	for i := range n {
		r := workspace.Member{Name: fmt.Sprintf("bogus-%02d", i), CAFingerprint: pki.Fingerprint(b.s.CA.Cert.Raw), CA: string(b.s.CA.PEM),
			AddedBy: "attic", Added: clock.Timestamp{Wall: time.Now().Add(1000 * time.Hour).UnixMilli(), Node: "attic"}}
		r.Sig, _ = b.s.CA.Sign(pki.PurposeMember, r.Signed())
		recs = append(recs, r)
	}
	return recs
}

// postMembers sends records to a's /node/v1/members with b's node
// certificate there.
func postMembers(t *testing.T, a, b *deck, recs []workspace.Member) int {
	t.Helper()
	x, _ := b.s.Node.Get(a.s.Node.Name)
	cert, err := tls.X509KeyPair([]byte(x.Cert), []byte(x.Key))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"members": recs})
	caCert, _ := x509.ParseCertificate(a.s.CA.Cert.Raw)
	resp, err := node.Pinned(caCert, []tls.Certificate{cert}).Post("https://"+a.addr+"/node/v1/members", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// A machine narrowed to act can't write the member list (403), and an admin
// one can't add records it neither is nor introduced, nor date them ahead:
// the list never fills, and an admin's introduction goes through.
func TestReviewActMemberFloodsList(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "loft", "garage")
	a, b, l, g := ds[0], ds[1], ds[2], ds[3]
	join(t, a, b, a.addr)
	join(t, a, l, a.addr)
	before := len(a.s.Node.Members())

	if code := postMembers(t, a, b, bogusRecords(b, 40)); code != http.StatusOK {
		t.Fatalf("admin attic's list: %d", code)
	}
	if n := len(a.s.Node.Members()); n != before {
		t.Fatalf("records attic neither is nor introduced were taken: %d members, was %d", n, before)
	}
	if err := a.s.Devices.SetScope("attic", access.Act); err != nil {
		t.Fatal(err)
	}
	if code := postMembers(t, a, b, bogusRecords(b, 40)); code != http.StatusForbidden {
		t.Fatalf("act-scoped attic POST /node/v1/members: %d", code)
	}
	if n := len(a.s.Node.Members()); n != before {
		t.Fatalf("studio lists %d members, was %d", n, before)
	}

	for _, d := range []*deck{a, b, l, g} {
		d.run(t)
	}
	join(t, l, g, l.addr) // garage joins loft (admin on studio)
	waitFor(t, "garage linked with studio through loft's introduction", 10*time.Second, func() bool { return linked(t, a, g) })
	if strings.Contains(readFile(l.s.Audit.Path), `"action":"introduce","status":400`) {
		t.Fatal("studio refused loft's introduction")
	}
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

// The token that answers an introduction is kept in the clear nowhere but
// in the new member's introductions.json until it is used: not in the
// introducer's outbox results, not in the member's outbox-seen.
func TestReviewTokenNotKeptInTheClear(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)
	for _, d := range ds {
		d.run(t)
	}
	join(t, b, c, b.addr)
	waitFor(t, "garage linked with studio", 10*time.Second, func() bool { return linked(t, a, c) })
	waitFor(t, "garage's token used and dropped", 5*time.Second, func() bool { tok, _ := pendingToken(t, c, "studio"); return tok == "" })
	token := regexp.MustCompile(`"token":"[0-9a-f]{48}"`)
	for _, d := range ds {
		_ = filepath.Walk(d.dir, func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return nil
			}
			if b, _ := os.ReadFile(p); token.Match(b) {
				t.Errorf("%s keeps a token in the clear in %s", d.s.Node.Name, filepath.Base(p))
			}
			return nil
		})
	}
}

// An introduction whose token can't be passed on to the new member (its
// outbox can't be written) stays in the introducer's outbox and goes again;
// once the token can be passed on, the new member joins.
func TestReviewIntroductionStaysUntilTheTokenIsPassedOn(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder the test can't write")
	}
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)
	blocked := filepath.Join(b.dir, "outbox", "garage")
	if err := os.MkdirAll(filepath.Dir(blocked), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(blocked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(blocked, 0o700) })
	for _, d := range ds {
		d.run(t)
	}
	join(t, b, c, b.addr)
	time.Sleep(time.Second)
	waiting := false
	for _, call := range b.s.Node.Waiting("studio") {
		waiting = waiting || call.Path == "/node/v1/introduce"
	}
	if !waiting {
		t.Fatal("the introduction left attic's outbox though its token wasn't passed on")
	}
	os.Chmod(blocked, 0o700)
	waitFor(t, "garage linked with studio once the token could be passed on", 10*time.Second, func() bool { return linked(t, a, c) })
}
