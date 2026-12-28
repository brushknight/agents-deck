package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// decks makes machines of a test workspace, each with its data folder set
// (calls from others keep their keys there).
func decks(t *testing.T, names ...string) []*deck {
	t.Helper()
	var out []*deck
	for _, n := range names {
		d := newDeck(t, n)
		d.s.Node.Dir = d.dir
		out = append(out, d)
	}
	return out
}

// run keeps d's links up until the test ends.
func (d *deck) run(t *testing.T) {
	t.Helper()
	d.s.Node.Dir = d.dir
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.s.Node.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// join has b join a's workspace with a code from a.
func join(t *testing.T, a, b *deck, addr string) {
	t.Helper()
	code, _, err := a.s.Node.Invite()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Node.Join(context.Background(), addr, code); err != nil {
		t.Fatal(err)
	}
}

// linked: each of a and b holds a certificate for the other, and each
// one's hello to the other answers.
func linked(t *testing.T, a, b *deck) bool {
	t.Helper()
	for _, p := range [][2]*deck{{a, b}, {b, a}} {
		x, ok := p[0].s.Node.Get(p[1].s.Node.Name)
		if !ok || x.Cert == "" {
			return false
		}
	}
	return b.hello(t, a, nil) == http.StatusOK && a.hello(t, b, nil) == http.StatusOK
}

func memberNames(d *deck) string {
	var names []string
	for _, m := range d.s.Node.Members() {
		names = append(names, m.Name)
	}
	return strings.Join(names, ",")
}

func digest(d *deck) string {
	list := map[string]workspace.Member{}
	for _, m := range d.s.Node.Members() {
		list[m.Name] = m
	}
	return workspace.Digest(list)
}

// A machine that joins with a code from the second member, not the first,
// ends up linked with both: the member it joined introduces it to the
// other, which gives it a token, and it joins that one with the token. All
// three hold the same signed member list.
func TestJoinViaAnyMember(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr) // attic joins studio
	for _, d := range []*deck{a, b, c} {
		d.run(t)
	}
	join(t, b, c, b.addr) // garage joins attic, not studio
	waitFor(t, "garage linked with studio", 10*time.Second, func() bool { return linked(t, a, c) })
	if !linked(t, b, c) || !linked(t, a, b) {
		t.Fatal("a pair lost its link")
	}
	// Studio took garage in with studio's own trust: a node with the join
	// scope, introduced by attic, in its audit log.
	if d, ok := a.s.Devices.Get("garage"); !ok || d.Kind != devices.Node || d.Scope != devices.NodeJoinScope {
		t.Fatalf("studio's device for garage: %+v", d)
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), "introduced by attic") {
		t.Errorf("studio's audit log doesn't say who introduced garage: %s", log)
	}
	waitFor(t, "the same member list everywhere", 10*time.Second, func() bool {
		return memberNames(a) == "attic,garage,studio" && digest(a) == digest(b) && digest(b) == digest(c)
	})
	for _, d := range []*deck{a, b, c} {
		for _, m := range d.s.Node.Members() {
			if len(m.Sig) == 0 || m.AddedBy == "" {
				t.Errorf("%s holds an unsigned record for %s", d.s.Node.Name, m.Name)
			}
		}
	}
	// Nothing waits any more: the tokens were used and forgotten. A token
	// passed on again while the first one's join ran is dropped on the
	// next turn of garage's loop, so this waits for it.
	waitFor(t, "no introductions left", 5*time.Second, func() bool {
		for _, d := range []*deck{a, b, c} {
			if j, e := d.s.Node.Introductions(); len(j)+len(e) != 0 {
				return false
			}
		}
		return true
	})
}

// A member out of reach when someone joins gets the introduction when it
// is back: it waits in the outbox of the member that was joined, and the
// new machine joins it then.
func TestIntroductionWaitsForAnAwayMember(t *testing.T) {
	fast(t)
	a, b, ra, _, _ := pair(t) // studio, attic; attic reaches studio through ra
	a.run(t)
	b.run(t)
	waitFor(t, "studio and attic linked", 5*time.Second, func() bool { return linked(t, a, b) })
	at := ra.addr
	ra.down() // studio is out of reach for attic

	c := decks(t, "garage")[0]
	c.run(t)
	join(t, b, c, b.addr)
	waitFor(t, "the introduction waiting for studio", 5*time.Second, func() bool {
		for _, call := range b.s.Node.Waiting("studio") {
			if call.Path == "/node/v1/introduce" {
				return true
			}
		}
		return false
	})
	time.Sleep(500 * time.Millisecond)
	if _, ok := a.s.Node.Get("garage"); ok {
		t.Fatal("studio heard of garage while it was out of reach")
	}

	ra.up(t, at) // studio is back
	waitFor(t, "garage linked with studio after studio came back", 15*time.Second, func() bool { return linked(t, a, c) })
	if n := len(b.s.Node.Waiting("studio")); n != 0 {
		t.Fatalf("%d calls still wait for studio", n)
	}
}

// joinBody is POST /node/v1/join with an introduction token.
func joinBody(t *testing.T, token, name, csr string, ca *pki.CA, proof []byte) []byte {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"token": token, "proof": proof, "name": name, "csr": csr, "ca": string(ca.PEM), "port": "7341"})
	return b
}

// postJoin sends a join to d's listener, pinned to its CA, and gives the
// status and error.
func postJoin(t *testing.T, d *deck, body []byte) (int, string) {
	t.Helper()
	caCert, _ := x509.ParseCertificate(d.s.CA.Cert.Raw)
	resp, err := node.Pinned(caCert, nil).Post("https://"+d.addr+"/node/v1/join", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e struct{ Error string }
	_ = json.NewDecoder(resp.Body).Decode(&e)
	return resp.StatusCode, e.Error
}

// pendingToken reads the introduction token d holds for a member.
func pendingToken(t *testing.T, d *deck, member string) (token, csr string) {
	t.Helper()
	var f struct {
		Pending []struct{ Name, Token, CSR string }
	}
	b, _ := os.ReadFile(filepath.Join(d.dir, "introductions.json"))
	_ = json.Unmarshal(b, &f)
	for _, p := range f.Pending {
		if p.Name == member {
			return p.Token, p.CSR
		}
	}
	return "", ""
}

// An introduction token works once, for the machine and CA it was given
// for, with that CA's proof: a made-up token, someone else's proof, another
// CA under the right name, and the real request sent again after the join
// finished are all refused.
func TestIntroductionTokenRefusedWhenForgedOrReplayed(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)
	a.run(t)
	b.run(t)
	join(t, b, c, b.addr) // garage doesn't run its links yet: it keeps the token it gets
	var token, csr string
	waitFor(t, "garage holding a token for studio", 10*time.Second, func() bool {
		token, csr = pendingToken(t, c, "studio")
		return token != ""
	})

	proof, _ := node.JoinProof(c.s.CA, "made-up-token", "garage", csr)
	if code, msg := postJoin(t, a, joinBody(t, "made-up-token", "garage", csr, c.s.CA, proof)); code != http.StatusUnauthorized {
		t.Fatalf("a made-up token: %d %s", code, msg)
	}
	impostor := decks(t, "garage")[0] // another machine by the same name, with its own CA
	wrongProof, _ := node.JoinProof(impostor.s.CA, token, "garage", csr)
	body := joinBody(t, token, "garage", csr, c.s.CA, wrongProof) // garage's CA, someone else's proof
	if code, msg := postJoin(t, a, body); code != http.StatusUnauthorized || !strings.Contains(msg, "proof") {
		t.Fatalf("another CA's proof: %d %s", code, msg)
	}
	otherCA, _ := node.JoinProof(impostor.s.CA, token, "garage", csr)
	if code, msg := postJoin(t, a, joinBody(t, token, "garage", csr, impostor.s.CA, otherCA)); code != http.StatusUnauthorized || !strings.Contains(msg, "CA") {
		t.Fatalf("the right name with another CA: %d %s", code, msg)
	}
	if _, ok := a.s.Devices.Get("garage"); ok {
		t.Fatal("a refused join left a device on studio")
	}

	c.run(t) // now garage uses its token
	waitFor(t, "garage linked with studio", 10*time.Second, func() bool { return linked(t, a, c) })
	realProof, _ := node.JoinProof(c.s.CA, token, "garage", csr)
	if code, msg := postJoin(t, a, joinBody(t, token, "garage", csr, c.s.CA, realProof)); code != http.StatusUnauthorized || !strings.Contains(msg, "used already") {
		t.Fatalf("the real request again: %d %s", code, msg)
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); !strings.Contains(string(log), `"action":"join","status":401,"detail":"`) {
		t.Errorf("studio's audit log lacks the refusals: %s", log)
	}
}

// Introductions and the member list are for machines: a phone's
// certificate gets 403 on /node/v1/members, and a machine whose scope was
// narrowed to act can't introduce anyone.
func TestIntroductionsForAdminMachinesOnly(t *testing.T) {
	fast(t)
	ds := decks(t, "studio", "attic", "garage")
	a, b, c := ds[0], ds[1], ds[2]
	join(t, a, b, a.addr)

	cert, certPEM, keyPEM, err := a.s.CA.NewDeviceKey("phone")
	if err != nil {
		t.Fatal(err)
	}
	_ = a.s.Devices.AddNetwork("phone", access.Admin, pki.SerialHex(cert), pki.Fingerprint(cert.Raw))
	phone, _ := tls.X509KeyPair(certPEM, keyPEM)
	caCert, _ := x509.ParseCertificate(a.s.CA.Cert.Raw)
	resp, err := node.Pinned(caCert, []tls.Certificate{phone}).Post("https://"+a.addr+"/node/v1/members", "application/json", strings.NewReader(`{"members":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a phone on /node/v1/members: %d", resp.StatusCode)
	}

	// Attic may only act on studio now: its introduction of garage is refused.
	if err := a.s.Devices.SetScope("attic", access.Act); err != nil {
		t.Fatal(err)
	}
	a.run(t)
	b.run(t)
	join(t, b, c, b.addr)
	waitFor(t, "studio refusing attic's introduction", 10*time.Second, func() bool {
		log, _ := os.ReadFile(b.s.Audit.Path)
		return strings.Contains(string(log), `"action":"introduce","status":403`)
	})
	if _, ok := a.s.Node.Get("garage"); ok {
		t.Fatal("studio took garage in on an act machine's word")
	}
}
