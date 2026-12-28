package golden

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// The rest of the wire, beside TestWire: the unix socket's own routes
// (/local), pairing a new device (POST /v1/pair) and the event stream (GET
// /v1/events), on every listener that serves them and the ones that don't.
// Like TestWire it pins the status, every header but Date, the body and the
// audit lines from the outside, while the HTTP code moves (T01b).

// localRequests are the unix socket's own routes: each with a body it
// takes, bad bodies, bodies past each limit, wrong methods and odd paths.
func localRequests() []wireReq {
	var out []wireReq
	add := func(method, path, body string) { out = append(out, wireReq{method, path, body}) }
	pad := func(n int) string { return strings.Repeat(" ", n) }
	// Devices (agentctl devices, pair).
	add("GET", "/local/devices", "")
	add("POST", "/local/devices", "")
	add("POST", "/local/devices/auto-approve", "")
	add("POST", "/local/devices/auto-approve", `{"scope": "view"}`)
	add("POST", "/local/devices/auto-approve", `{"usb": true, "scope": "admin"}`)
	add("POST", "/local/devices/auto-approve", `{"usb": true,`+pad(1025-len(`{"usb": true, "scope": "view"}`))+` "scope": "view"}`)
	add("POST", "/local/devices/auto-approve", `{"usb": true, "scope": "view"}`)
	add("GET", "/local/devices/auto-approve", "")
	add("POST", "/local/devices/code", "")
	add("POST", "/local/devices/code", `{"name": "desk-new", "scope": "boss"}`)
	add("POST", "/local/devices/code", `{"name": "Desk New!", "scope": "view"}`)
	add("POST", "/local/devices/code", `{"name": "desk-new",`+pad(4097-len(`{"name": "desk-new", "scope": "view"}`))+` "scope": "view"}`)
	add("POST", "/local/devices/code", `{"name": "desk-new", "scope": "view"}`)
	add("POST", "/local/devices/code", `{"name": "desk-viewer"}`)
	add("POST", "/local/devices/provision", "not json")
	add("POST", "/local/devices/provision", `{"name": "desk-ssh"}`)
	add("POST", "/local/devices/desk-viewer/scope", `{"scope": "act"}`)
	add("POST", "/local/devices/desk-viewer/scope", `{"scope": "boss"}`)
	add("POST", "/local/devices/desk-viewer/scope", "")
	add("POST", "/local/devices/desk-viewer/approve", "")
	add("POST", "/local/devices/desk-viewer/repair", "")
	add("POST", "/local/devices/desk-viewer/fly", "")
	add("POST", "/local/devices/"+nobody+"/revoke", "")
	add("GET", "/local/devices/desk-viewer/revoke", "")
	add("POST", "/local/devices/desk-viewer", "")
	add("POST", "/local/devices/desk-viewer/revoke/now", "")
	add("POST", "/local/devices/desk-viewer/revoke", "")
	add("POST", "/local/devices/desk-viewer/remove", "")
	add("POST", "/local/devices/desk-viewer/remove", "")
	// Machines (agentctl machines).
	add("GET", "/local/machines", "")
	add("POST", "/local/machines", "")
	add("POST", "/local/machines/invite", "")
	add("GET", "/local/machines/invite", "")
	add("POST", "/local/machines/join", "")
	add("POST", "/local/machines/join", `{"address": "192.0.2.10:7341"}`)
	add("POST", "/local/machines/join", `{"address": "192.0.2.10:7341",`+pad(4097-len(`{"address": "192.0.2.10:7341", "code": "AB12C-D34EF"}`))+` "code": "AB12C-D34EF"}`)
	add("POST", "/local/machines/remove", "")
	add("POST", "/local/machines/remove", `{"name": "attic"}`)
	add("GET", "/local/outbox", "")
	add("POST", "/local/outbox", "")
	add("POST", "/local/outbox/cancel", "")
	add("POST", "/local/outbox/cancel", `{"key": "k0none"}`)
	add("POST", "/local/machines/leave", "")
	// Deck Link boards (agentctl link).
	add("GET", "/local/link", "")
	add("POST", "/local/link", "")
	add("PUT", "/local/link", "")
	add("POST", "/local/link/wifi", "")
	add("POST", "/local/link/wifi", `{"ssid": "home"}`)
	add("POST", "/local/link/wifi", `{"device": "`+boardName+`", "ssid": "", "password": "secret-pass"}`)
	add("POST", "/local/link/wifi", `{"device": "`+boardName+`", "ssid": "home", "password": "short"}`)
	add("POST", "/local/link/wifi", `{"device": "`+boardName+`", "ssid": "home", "password": "secret-pass"}`)
	add("POST", "/local/link/wifi", `{"device": "offline-board", "ssid": "home", "password": "secret-pass"}`)
	add("POST", "/local/link/wifi", `{"device": "`+boardName+`", "forget": true}`)
	add("POST", "/local/link/wifi", `{"device": "desk-panel", "useDefault": true}`)
	add("POST", "/local/link/wifi", `{"device": "`+nobody+`", "useDefault": true}`)
	add("POST", "/local/link/wifi", `{"device": "`+boardName+`",`+pad(4097-len(`{"device": "`+boardName+`", "forget": true}`))+` "forget": true}`)
	add("GET", "/local/link/wifi", "")
	add("POST", "/local/link/wifi-default", "")
	add("POST", "/local/link/wifi-default", `{"ssid": "home", "password": "short"}`)
	add("POST", "/local/link/wifi-default", `{"ssid": "home", "password": "secret-pass"}`)
	add("POST", "/local/link/wifi-default", `{"forget": true}`)
	add("GET", "/local/link/wifi-default", "")
	add("GET", "/local/link/firmware", "")
	add("POST", "/local/link/firmware", "")
	add("POST", "/local/link/firmware", `{"device": "`+boardName+`", "board": "oled-tile"}`)
	add("POST", "/local/link/firmware", `{"device": "`+boardName+`", "board": "oled-tile", "version": "1.2.0", "file": "/work/fw/app.bin"}`)
	add("PUT", "/local/link/firmware", `{"device": "offline-board", "board": "oled-tile", "version": "1.2.0", "file": "/work/fw/app.bin"}`)
	add("DELETE", "/local/link/firmware", "")
	// Config edits (agentctl set, link add and rm, account add, default and rm).
	add("POST", "/local/config", "")
	add("POST", "/local/config", `{"op": "set", "key": "deviceAddr", "value": ":7341"}`)
	add("POST", "/local/config", `{"op": "set", "key": "nope", "value": "1"}`)
	add("POST", "/local/config", `{"op": "link-add", "port": "/dev/cu.usbmodem-test", "baud": 115200}`)
	add("POST", "/local/config", `{"op": "account-rm", "name": "personal"}`)
	add("POST", "/local/config", `{"op": "set",`+pad(8193-len(`{"op": "set", "key": "deviceAddr"}`))+` "key": "deviceAddr"}`)
	add("GET", "/local/config", "")
	// The CLI's own calls.
	add("POST", "/local/agents", "")
	add("POST", "/local/agents", `{"title": "no folder"}`)
	add("POST", "/local/agents", `{"dir": "/work/new", "title": "new",`+pad(8193-len(`{"dir": "/work/new", "title": "new", "tool": "sim"}`))+` "tool": "sim"}`)
	add("POST", "/local/agents", `{"dir": "/work/new", "title": "new", "tool": "sim"}`)
	add("GET", "/local/agents", "")
	add("PUT", "/local/agents", "")
	add("GET", "/local/history", "")
	add("POST", "/local/history", "")
	add("POST", "/local/resume", "")
	add("POST", "/local/resume", `{"sessionId": "5e551011-aaaa-4bbb-8ccc-dddddddddddd", "cwd": "/work/notes", "title": "notes"}`)
	add("POST", "/local/resume", `{"sessionId": "5e551011",`+pad(8193-len(`{"sessionId": "5e551011", "cwd": "/work/notes"}`))+` "cwd": "/work/notes"}`)
	add("GET", "/local/resume", "")
	add("POST", "/local/login-code", "")
	add("GET", "/local/login-code", "")
	add("GET", "/local/telegram", "")
	add("POST", "/local/telegram", `{"op": "status"}`)
	add("GET", "/local/telegram/", "")
	add("GET", "/local/mcp", "")
	add("POST", "/local/mcp", `{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}`)
	// Odd paths.
	for _, p := range []string{"/local", "/local/", "/local/nothing", "/local//devices", "/local/devices/", "/LOCAL/devices",
		"/local/devices?x=1", "/local/../v1/state", "/local/%64evices", "/local/./devices", "/local/machines/", "/local/link/"} {
		add("GET", p, "")
	}
	for _, p := range []string{"/local/devices//revoke", "/local/devices/desk-panel/", "/local/link/wifi/", "/local/agents/",
		"/local/login-code?x=1", "/local/machines/invite/"} {
		add("POST", p, "")
	}
	add("BREW", "/local/devices", "")
	add("OPTIONS", "/local/devices", "")
	add("HEAD", "/local/devices", "")
	add("HEAD", "/local/link", "")
	return out
}

// localElsewhere are /local routes asked on the other listeners, which
// don't serve them.
var localElsewhere = []wireReq{
	{"GET", "/local/devices", ""}, {"POST", "/local/devices/code", `{"name": "desk-new", "scope": "view"}`},
	{"POST", "/local/devices/desk-panel/revoke", ""}, {"GET", "/local/machines", ""}, {"POST", "/local/machines/invite", ""},
	{"GET", "/local/link", ""}, {"POST", "/local/link/wifi", `{"device": "` + boardName + `", "forget": true}`},
	{"POST", "/local/config", `{"op": "set", "key": "deviceAddr", "value": ":7341"}`},
	{"POST", "/local/agents", `{"dir": "/work/new", "title": "new", "tool": "sim"}`}, {"GET", "/local/agents", ""},
	{"POST", "/local/login-code", ""}, {"GET", "/local/telegram", ""}, {"GET", "/local/mcp", ""},
	{"POST", "/v1/pair", `{"code": "wrong", "csr": ""}`}, {"GET", "/v1/pair", ""},
}

// withSockets gives the deck what the unix socket's optional routes need:
// a workspace, Deck Link's calls, config edits and the Telegram bridge, all
// fakes with fixed answers.
func withSockets(d *deck) {
	s := d.srv
	s.DeviceURL = "https://golden-mac.local:7341"
	s.ServerFingerprint = strings.Repeat("ab", 32)
	s.Node = &node.Manager{Name: "golden-mac", Version: "0.0.0-golden", CA: s.CA, Devices: s.Devices, Audit: s.Audit,
		Path: filepath.Join(d.dir, "machines.json"), DevicePort: "7341"}
	s.Node.Dir = d.dir // the outbox
	s.LinkUpgrade = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "a Deck Link stream would start here")
	}
	s.LinkStatus = func() any {
		return map[string]any{"ports": []string{"/dev/cu.usbmodem-test"}, "boards": []map[string]string{{"name": boardName, "via": "usb"}}}
	}
	s.LinkWifi = func(device, ssid, password string, forget bool) (int, string) {
		if device == "offline-board" {
			return http.StatusConflict, "offline-board isn't connected over USB"
		}
		return http.StatusOK, "sent"
	}
	s.LinkWifiDefault = func(ssid, password string, forget bool) error {
		if ssid == "broken" {
			return errors.New("the secret store said no")
		}
		return nil
	}
	s.LinkWifiUseDefault = func(device string) (int, string) {
		if device == "desk-panel" {
			return http.StatusNotFound, "desk-panel isn't connected over USB"
		}
		return http.StatusOK, "sent"
	}
	s.LinkFirmware = func(device, board, version, file string) (int, string) {
		if device == "offline-board" {
			return http.StatusConflict, "offline-board isn't on Wi-Fi"
		}
		return http.StatusAccepted, "offered " + board + " " + version
	}
	s.LinkFirmwareStatus = func() any {
		return []map[string]string{{"device": boardName, "board": "oled-tile", "version": "1.1.0"}}
	}
	d.handlers().EditConfig = func(e local.ConfigEdit) (string, error) {
		if e.Key == "nope" {
			return "", errors.New("no setting called nope")
		}
		return "made: " + e.Op, nil
	}
	s.Telegram = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, "{\"telegram\": %q}\n", r.Method+" "+r.URL.Path)
	})
}

var (
	// pemBlock is a PEM block, JSON-escaped, in a body.
	pemBlock = regexp.MustCompile(`-----BEGIN ([A-Z ]+)-----(\\n|\n)[A-Za-z0-9+/=\\n\n]+-----END [A-Z ]+-----(\\n|\n)?`)
	// fingerprint is a SHA-256 in hex: the CA's changes with each deck.
	fingerprint = regexp.MustCompile(`\b[0-9a-f]{64}\b`)
	codeField   = regexp.MustCompile(`"code":"[^"]*"`)
	// colonPrint is a SHA-256 as the CLI shows it; certSerial a certificate's serial.
	colonPrint = regexp.MustCompile(`sha256:([0-9A-F]{2}:){31}[0-9A-F]{2}`)
	certSerial = regexp.MustCompile(`"certSerial":"[0-9a-f]+"`)
	headLength = regexp.MustCompile(`Content-Length: \d+`)
	keyField   = regexp.MustCompile(`"key":"[a-z0-9]{6,}"`)
)

// scrubLocal takes the random parts out of a /local body or audit line: a
// pairing or join code, a key, a certificate, a fingerprint.
func scrubLocal(s string) string {
	s = pemBlock.ReplaceAllString(s, "<pem $1>")
	s = codeField.ReplaceAllString(s, `"code":"<code>"`)
	s = colonPrint.ReplaceAllString(s, "sha256:<print>")
	s = certSerial.ReplaceAllString(s, `"certSerial":"<serial>"`)
	s = keyField.ReplaceAllString(s, `"key":"<key>"`)
	return fingerprint.ReplaceAllStringFunc(s, func(m string) string {
		if m == strings.Repeat("ab", 32) {
			return m
		}
		return "<sha256>"
	})
}

func TestWireLocal(t *testing.T) {
	var b strings.Builder
	for _, via := range []string{"local", "local+", "net:desk-boss", "net:", "web"} {
		var setup func(*deck)
		if via == "local+" {
			setup = withSockets
		}
		d := newWireDeckWith(t, setup)
		d.scrub = scrubLocal
		n := &ids{}
		fmt.Fprintf(&b, "# %s\n", via)
		reqs := localElsewhere
		if strings.HasPrefix(via, "local") {
			reqs = localRequests()
		}
		for _, q := range reqs {
			out := strings.Replace(d.send(t, strings.TrimSuffix(via, "+"), q, n), "local ", via+" ", 1)
			if q.method == http.MethodHead && q.path == "/local/devices" {
				// The list's length, with the random certificate serials in it.
				out = headLength.ReplaceAllString(out, "Content-Length: <set>")
			}
			b.WriteString(out)
		}
		b.WriteString("\n")
	}
	check(t, "wire-local.txt", tidy(b.String()))
}

// newCSR is a certificate request for a key made now, as a device makes it.
func newCSR(t *testing.T, name string) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// POST /v1/pair, all the way: a code from the socket, the pairing without a
// certificate on the network listener, the code spent, and the paired
// certificate's name and issuer; then what the other listeners and a paired
// device get on the same route.
func TestWirePair(t *testing.T) {
	var b strings.Builder
	d := newWireDeck(t)
	d.scrub = scrubLocal
	n := &ids{}
	code := func(name, scope string) string {
		t.Helper()
		r, err := http.Post(d.local.URL+"/local/devices/code", "application/json",
			strings.NewReader(`{"name": "`+name+`", "scope": "`+scope+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out struct{ Code string }
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil || out.Code == "" {
			t.Fatalf("code: %d %v", r.StatusCode, err)
		}
		_ = d.trail(t, n)
		return out.Code
	}
	body := func(code, csr string) string {
		j, _ := json.Marshal(map[string]string{"code": code, "csr": csr})
		return string(j)
	}
	c1, c2 := code("desk-odd", "view"), code("desk-new", "view")
	csr := newCSR(t, "desk-new")
	reqs := []struct {
		via string
		q   wireReq
	}{
		{"net:", wireReq{"POST", "/v1/pair", body("WRONG-CODE0", csr)}},
		{"net:", wireReq{"POST", "/v1/pair", body(c1, "not a csr")}},
		{"net:", wireReq{"POST", "/v1/pair", body(c1, csr)}},
		{"net:", wireReq{"POST", "/v1/pair", body(c2, csr)}},
		{"net:", wireReq{"POST", "/v1/pair", body(c2, csr)}},
		{"net:", wireReq{"PUT", "/v1/pair", body(c2, csr)}},
		{"net:", wireReq{"POST", "/v1/pair/", body(c2, csr)}},
		{"net:", wireReq{"POST", "/v1/pair?x=1", body(c2, csr)}},
		{"net:", wireReq{"POST", "/v1/pair?x=1", body(code("desk-five", "admin"), newCSR(t, "desk-five"))}},
		{"net:", wireReq{"POST", "/v1/pair", `{"code": "x",` + strings.Repeat(" ", 16384) + `"csr": ""}`}},
		{"net:desk-boss", wireReq{"POST", "/v1/pair", body(code("desk-two", "act"), csr)}},
		{"local", wireReq{"POST", "/v1/pair", body(code("desk-three", "act"), csr)}},
		{"web", wireReq{"POST", "/v1/pair", body(code("desk-four", "act"), csr)}},
	}
	for _, r := range reqs {
		out := d.send(t, r.via, r.q, n)
		b.WriteString(out)
	}
	// The paired device: on the list, with the scope its code gave.
	res, err := http.Get(d.local.URL + "/local/devices")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Devices []struct {
			Name, Scope, Kind string
		}
	}
	_ = json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	for _, x := range list.Devices {
		fmt.Fprintf(&b, "device %s %s %s\n", x.Name, x.Kind, x.Scope)
	}
	check(t, "wire-pair.txt", tidy(b.String()))
}

// eventVias are where GET /v1/events is asked: every listener, as each
// scope, and without a certificate.
var eventVias = []string{"local", "net:desk-viewer", "net:desk-panel", "net:desk-boss", "net:", "web"}

// openEvents asks GET /v1/events on via (with query, method) and gives the
// status line and headers, and the frames as they come, until cancel.
func (d *wireDeck) openEvents(t *testing.T, via, method, query string) (head string, frames <-chan [2]string, body string, cancel func()) {
	t.Helper()
	base := d.local.URL
	switch {
	case strings.HasPrefix(via, "net:"):
		base = d.net.URL
	case via == "web":
		base = d.web.URL
	}
	ctx, stop := context.WithCancel(context.Background())
	r, err := http.NewRequestWithContext(ctx, method, base+"/v1/events"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case strings.HasPrefix(via, "net:") && via != "net:":
		r.Header.Set("X-Golden-Device", strings.TrimPrefix(via, "net:"))
	case via == "web":
		r.Host = "127.0.0.1:7340"
		r.Header.Set("Cookie", "agentsterm_session_7340=golden-session")
		r.Header.Set("X-Deck-Key", "golden-key")
		r.Header.Set("Origin", "http://127.0.0.1:7340")
	}
	tr := &http.Transport{}
	res, err := (&http.Client{Transport: tr, CheckRedirect: noRedirect.CheckRedirect}).Do(r)
	if err != nil {
		stop()
		tr.CloseIdleConnections()
		t.Fatalf("%s %s /v1/events: %v", via, method, err)
	}
	var h strings.Builder
	fmt.Fprintf(&h, "%s %s /v1/events%s\n  -> %d\n", via, method, query, res.StatusCode)
	for _, k := range sortedHeader(res.Header) {
		if k != "Date" {
			fmt.Fprintf(&h, "  %s: %s\n", k, strings.Join(res.Header[k], ", "))
		}
	}
	if res.Header.Get("Content-Type") != "text/event-stream" || method == http.MethodHead {
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		stop()
		tr.CloseIdleConnections() // a HEAD's stream ends when its connection does
		return h.String(), nil, strings.TrimSpace(string(b)), func() {}
	}
	// A test that fails before it cancels still ends the stream, so the
	// servers can close.
	t.Cleanup(func() { stop(); res.Body.Close(); tr.CloseIdleConnections() })
	ch := make(chan [2]string, 32)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer close(ch)
		rd := bufio.NewReader(res.Body)
		var event, data string
		for {
			l, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			l = strings.TrimSuffix(l, "\n")
			switch {
			case strings.HasPrefix(l, "event: "):
				event = l
			case strings.HasPrefix(l, "data: "):
				data = strings.TrimPrefix(l, "data: ")
			case l == ": ping":
				ch <- [2]string{": ping", ""}
			case l == "" && event != "":
				ch <- [2]string{event, data}
				event, data = "", ""
			}
		}
	}()
	return h.String(), ch, "", func() {
		stop()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: /v1/events didn't end within 5 s of the cancel", via)
		}
		res.Body.Close()
		tr.CloseIdleConnections()
	}
}

// frameOf waits for the first frame of the kind want, as a line.
func frameOf(t *testing.T, frames <-chan [2]string, after, want string) string {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatalf("/v1/events ended after %s", after)
			}
			if f[0] != want {
				continue
			}
			data := wireTimes.ReplaceAllString(f[1], "<now>")
			if len(data) > 200 {
				data = fmt.Sprintf("%d bytes, sha256 %x", len(data), sha256.Sum256([]byte(data)))
			}
			return fmt.Sprintf("  %-26s %s | %s\n", after+":", want, data)
		case <-timeout:
			t.Fatalf("/v1/events sent no %q after %s", want, after)
		}
	}
}

func TestWireEvents(t *testing.T) {
	var b strings.Builder
	for _, via := range eventVias {
		d := newWireDeck(t)
		head, frames, body, cancel := d.openEvents(t, via, "GET", "")
		b.WriteString(head)
		if frames == nil {
			fmt.Fprintf(&b, "  body: %s\n", body)
			for _, l := range d.trail(t, &ids{}) {
				fmt.Fprintf(&b, "  %s\n", l)
			}
			b.WriteString("\n")
			continue
		}
		b.WriteString(frameOf(t, frames, "first", "event: state"))
		if _, err := d.srv.Links.Link(idle, busy); err != nil {
			t.Fatal(err)
		}
		b.WriteString(frameOf(t, frames, "link k3f9a2 and m7q2xd", "event: map"))
		d.srv.Traffic.Add(traffic.Event{From: "local", To: idle, At: t0})
		b.WriteString(frameOf(t, frames, "traffic local to k3f9a2", "event: traffic"))
		if err := d.srv.Positions.Apply(positionsMove(t), nil); err != nil {
			t.Fatal(err)
		}
		b.WriteString(frameOf(t, frames, "a tile moved", "event: map"))
		d.srv.Store.Touch()
		b.WriteString(frameOf(t, frames, "the store changed", "event: state"))
		cancel()
		// Nothing was audited: a read.
		for _, l := range d.trail(t, &ids{}) {
			if strings.HasPrefix(l, "audit") {
				fmt.Fprintf(&b, "  %s\n", l)
			}
		}
		b.WriteString("\n")
	}
	// Asked another way: with a query, as HEAD.
	d := newWireDeck(t)
	head, frames, _, cancel := d.openEvents(t, "local", "GET", "?since=0")
	b.WriteString(head)
	b.WriteString(frameOf(t, frames, "first", "event: state"))
	cancel()
	for _, via := range []string{"net:desk-viewer", "net:desk-boss", "local"} {
		head, _, body, _ := d.openEvents(t, via, "HEAD", "")
		b.WriteString(head)
		fmt.Fprintf(&b, "  body: %s\n", body)
	}
	check(t, "wire-events.txt", tidy(b.String()))
}

// positionsMove moves one tile on the agent map.
func positionsMove(t *testing.T) agentmap.Move {
	t.Helper()
	return agentmap.Move{Nodes: map[string]agentmap.Point{idle: {X: 240, Y: 120}}}
}
