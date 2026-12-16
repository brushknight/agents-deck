package golden

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// csr is a certificate request for a new key, in PEM.
func csr(t *testing.T, name string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// serial is a certificate's serial number in an audit line.
var serial = regexp.MustCompile(`certificate [0-9A-Fa-f:]+`)

// keysOf is a JSON object's keys, with the values of those in show.
func keysOf(raw []byte, show ...string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return body(raw)
	}
	var out []string
	for _, k := range sorted(m) {
		if contains(show, k) {
			k += "=" + string(m[k])
		}
		out = append(out, k)
	}
	return "{" + strings.Join(out, " ") + "}"
}

// steps is a golden file in sections: each step's answer, then the lines it left.
type steps struct {
	t *testing.T
	b strings.Builder
	d *deck
	n *ids
}

func (l *steps) section(title string, d *deck) {
	l.d, l.n = d, &ids{}
	d.trail(l.t, l.n)
	fmt.Fprintf(&l.b, "\n# %s\n", title)
}

func (l *steps) step(what, answer string) {
	fmt.Fprintf(&l.b, "== %s -> %s\n", what, answer)
	lines := l.d.trail(l.t, l.n)
	sort.Strings(lines) // the queue worker takes its agents in any order
	for _, x := range lines {
		l.b.WriteString("  " + serial.ReplaceAllString(x, "certificate <serial>") + "\n")
	}
}

// local runs a request on the socket and returns its status and body keys.
func (l *steps) local(method, path, body string, show ...string) string {
	w := l.d.local(method, path, body, nil)
	return fmt.Sprintf("%d %s", w.Code, keysOf(w.Body.Bytes(), show...))
}

// The audit lines that aren't a /v1 call's: pairing a device (over the
// network and over Deck Link), approving a board on its Hello, the socket's
// device and Deck Link management, the queue worker, and /admin/v1 (with
// a stand-in for the management API: the wrapper is what is pinned here).
func TestAuditMore(t *testing.T) {
	l := &steps{t: t}
	l.b.WriteString("# each step's answer (status, and the body's keys), then the audit lines and traffic it left\n")

	l.section("pairing a device over the network: a code on the socket, then POST /v1/pair without a certificate", newDeck(t, false))
	w := l.d.local("POST", "/local/devices/code", `{"name": "desk-new", "scope": "act"}`, nil)
	var code struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &code)
	l.step("POST /local/devices/code desk-new act", fmt.Sprintf("%d %s", w.Code, keysOf(w.Body.Bytes())))
	b, _ := json.Marshal(map[string]string{"code": code.Code, "csr": csr(t, "desk-new")})
	pw := l.d.device("", "POST", "/v1/pair", string(b))
	l.step("POST /v1/pair", fmt.Sprintf("%d %s", pw.Code, keysOf(pw.Body.Bytes(), "name")))
	l.step("POST /local/devices/provision desk-ssh view", l.local("POST", "/local/devices/provision", `{"name": "desk-ssh", "scope": "view"}`, "name"))
	l.step("GET /local/devices", l.local("GET", "/local/devices", ""))

	l.section("a board on a registered USB port, approved by itself on its Hello, pairs for Wi-Fi", newDeck(t, false))
	l.step("POST /local/devices/auto-approve on, act", l.local("POST", "/local/devices/auto-approve", `{"usb": true, "scope": "act"}`, "usb", "scope"))
	bd := plugInUSB(t, l.d)
	l.step("Hello on golden-port", "welcome "+bd.welcome)
	f := bd.answer(bd.send(&linkpb.Frame{Body: &linkpb.Frame_CertRequest{CertRequest: &linkpb.CertRequest{Csr: []byte(csr(t, boardName))}}}))
	l.step("CertRequest", fmt.Sprintf("%s, for %s", bodyName(f), f.GetCertIssued().GetDeviceName()))
	for _, act := range []string{"scope", "repair", "revoke", "approve", "remove"} {
		l.step("POST /local/devices/"+boardName+"/"+act, l.local("POST", "/local/devices/"+boardName+"/"+act, `{"scope": "admin"}`))
	}
	l.step("POST /local/devices/nobody/revoke", l.local("POST", "/local/devices/nobody/revoke", ""))
	l.step("POST /local/devices/auto-approve off", l.local("POST", "/local/devices/auto-approve", `{"usb": false}`, "usb", "scope"))

	l.section("Deck Link on the socket, with stand-ins for the boards (the password is never in a line)", newDeck(t, false))
	l.d.srv.LinkWifi = func(device, ssid, password string, forget bool) (int, string) { return http.StatusNoContent, "" }
	l.d.srv.LinkWifiDefault = func(ssid, password string, forget bool) error {
		if ssid == "locked" {
			return errors.New("the secret store is locked")
		}
		return nil
	}
	l.d.srv.LinkFirmware = func(device, board, version, file string) (int, string) { return http.StatusAccepted, "offered" }
	if _, err := l.d.srv.Devices.Board("AA:BB:CC:00:11:22", "oled-tile", "1.0"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, body string }{
		{"/local/link/wifi", `{"device": "oled-tile-001122", "ssid": "garden", "password": "secret-pass"}`},
		{"/local/link/wifi", `{"device": "oled-tile-001122", "forget": true}`},
		{"/local/link/wifi", `{"device": "oled-tile-001122", "useDefault": true}`},
		{"/local/link/wifi-default", `{"ssid": "garden", "password": "secret-pass"}`},
		{"/local/link/wifi-default", `{"forget": true}`},
		{"/local/link/wifi-default", `{"ssid": "locked", "password": "secret-pass"}`},
		{"/local/link/firmware", `{"device": "oled-tile-001122", "board": "oled-tile", "version": "1.1.0", "file": "/work/fw.bin"}`},
	} {
		l.step("POST "+c.path+" "+c.body, l.local("POST", c.path, c.body, "sent", "message", "error"))
	}

	l.section("the queue worker, its first round: k3f9a2 (idle) takes its prompt; e1x2t3 runs in another terminal", newDeck(t, false))
	for _, q := range []struct{ agent, by string }{{idle, "desk-panel"}, {byHand, "mcp:doer"}} {
		it, _, err := l.d.srv.Queue.Add(q.agent, "queued earlier", q.by, false)
		if err != nil {
			t.Fatal(err)
		}
		l.n.add(it.ID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.d.srv.RunQueue(ctx); close(done) }()
	for end := time.Now().Add(5 * time.Second); l.d.srv.Queue.Count(idle) > 0 || auditLines(t, l.d) < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the queue worker delivered nothing in 5 s")
		}
	}
	cancel()
	<-done
	l.step("RunQueue", fmt.Sprintf("left in the queues: k3f9a2 %d, e1x2t3 %d", l.d.srv.Queue.Count(idle), l.d.srv.Queue.Count(byHand)))

	l.section("/admin/v1 on the dashboard and on the socket (a stand-in answers 204, or 200 to a GET)", newDeck(t, false))
	l.d.srv.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	l.step("web POST /admin/v1/settings", fmt.Sprint(l.d.web("POST", "/admin/v1/settings", `{}`).Code))
	l.step("web GET /admin/v1/settings", fmt.Sprint(l.d.web("GET", "/admin/v1/settings", "").Code))
	l.step("local DELETE /admin/v1/projects/p2docs", l.local("DELETE", "/admin/v1/projects/p2docs", ""))
	l.step("network admin device POST /admin/v1/settings", fmt.Sprint(l.d.device(deviceOf[devices.Admin], "POST", "/admin/v1/settings", "").Code))

	l.section("the socket's other writes: none is audited", newDeck(t, false))
	l.step("POST /local/agents", l.local("POST", "/local/agents", `{"dir": "/work/new", "tool": "claude"}`, "id"))
	l.step("POST /local/resume", l.local("POST", "/local/resume", `{"sessionId": "0b7c1a52-1111-4222-8333-944455556666", "cwd": "/work"}`, "id"))
	l.step("POST /local/login-code", l.local("POST", "/local/login-code", ""))
	l.step("POST /hook?agent=k3f9a2", l.local("POST", "/hook?agent="+idle, `{"hook_event_name": "Stop"}`))
	l.step("POST /statusline", l.local("POST", "/statusline?dir=/work", `{}`))
	check(t, "audit-more.txt", tidy(l.b.String()))
}

// auditLines counts the lines in d's audit log.
func auditLines(t *testing.T, d *deck) int {
	b, err := os.ReadFile(d.srv.Audit.Path)
	if err != nil {
		return 0
	}
	return strings.Count(string(b), "\n")
}

// plugInUSB starts a Deck Link session for a new board on a registered USB
// port, as the deck's port manager does, and reads its Welcome.
func plugInUSB(t *testing.T, d *deck) *usbBoard {
	t.Helper()
	b := helloOn(t, d, "golden-port")
	w := b.next().GetWelcome()
	return &usbBoard{board: b, welcome: fmt.Sprintf("%s, approved %v, scope %s", w.GetDeviceName(), w.GetApproved(), w.GetScope())}
}

type usbBoard struct {
	*board
	welcome string
}
