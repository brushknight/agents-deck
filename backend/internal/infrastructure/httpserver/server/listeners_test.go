package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The security model in docs/protocol.md, pinned on the listeners: TLS 1.3
// with a device certificate on the network listener, pairing only without
// one, the dashboard on 127.0.0.1 behind its cookie session, and a unix
// socket only this user may open.

func TestTLSConfigIsTLS13WithAnOptionalCertificate(t *testing.T) {
	s, _ := newTestServer()
	cert, err := s.CA.ServerCert(filepath.Join(t.TempDir(), "srv.pem"), filepath.Join(t.TempDir(), "srv.key"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.TLSConfig(cert)
	if cfg.MinVersion != tls.VersionTLS13 || cfg.MaxVersion != 0 {
		t.Errorf("versions: min %x max %x, want TLS 1.3 and up", cfg.MinVersion, cfg.MaxVersion)
	}
	if cfg.ClientAuth != tls.VerifyClientCertIfGiven {
		t.Errorf("client auth: %v, want a certificate verified when given", cfg.ClientAuth)
	}
	if cfg.ClientCAs == nil || cfg.VerifyConnection == nil || len(cfg.Certificates) != 1 {
		t.Errorf("config: CAs %v, VerifyConnection set %v, %d certificates", cfg.ClientCAs != nil, cfg.VerifyConnection != nil, len(cfg.Certificates))
	}
	if cfg.InsecureSkipVerify {
		t.Error("InsecureSkipVerify is set")
	}

	srv, panel := tlsServer(t, s, "panel")
	r, err := panel.Get(srv.URL + "/v1/state")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("negotiated %v, want TLS 1.3", r.TLS)
	}
}

// A connection without a certificate reaches POST /v1/pair and nothing else
// of the API: every other path, a board's link and firmware included, is
// answered 401 before any handler runs.
func TestNoCertificateOnlyReachesPairing(t *testing.T) {
	s, _ := newTestServer()
	var reached atomic.Int32
	s.DeviceLink = func(w http.ResponseWriter, r *http.Request, d devices.Device) { reached.Add(1) }
	s.DeviceFirmware = func(w http.ResponseWriter, r *http.Request, d devices.Device) { reached.Add(1) }
	s.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) })
	srv, anon := tlsServer(t, s, "")
	const refused = "this device isn't paired: run `agentctl pair` on the Mac"
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/state"}, {"POST", "/v1/agents/a1/focus"}, {"GET", "/v1/link"}, {"GET", "/v1/firmware/board/1.0.0"},
		{"GET", "/v1/pair"}, {"PUT", "/v1/pair"}, {"POST", "/v1/pair/"}, {"GET", "/admin/v1/diagnostics"},
		{"GET", "/local/devices"}, {"GET", "/"}, {"GET", "/settings"}, {"POST", "/mcp"},
	} {
		req, _ := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(`{}`))
		r, err := anon.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", c.method, c.path, err)
		}
		var body struct{ Error string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized || body.Error != refused {
			t.Errorf("%s %s without a certificate: %d %q", c.method, c.path, r.StatusCode, body.Error)
		}
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("a handler behind the certificate ran %d times", n)
	}
	// Pairing itself is reached: a body it can't read is its 400, not 401.
	r, err := anon.Post(srv.URL+"/v1/pair", "application/json", strings.NewReader(`not json`))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Errorf("POST /v1/pair without a certificate: %d, want pairing's 400", r.StatusCode)
	}
}

// A certificate the deck doesn't know fails the handshake: one its CA
// signed for no registered device, one another CA signed, and a revoked
// device's. The handler never runs for any of them.
func TestHandshakeRefusesUnknownCertificates(t *testing.T) {
	s, _ := newTestServer()
	dir := t.TempDir()
	cert, err := s.CA.ServerCert(filepath.Join(dir, "srv.pem"), filepath.Join(dir, "srv.key"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var ran atomic.Int32
	h := s.DeviceHandler()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran.Add(1)
		h.ServeHTTP(w, r)
	}))
	srv.TLS = s.TLSConfig(cert)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshakes
	srv.StartTLS()
	t.Cleanup(srv.Close)

	_, strangerPEM, strangerKey, err := s.CA.NewDeviceKey("stranger") // signed, never registered
	if err != nil {
		t.Fatal(err)
	}
	stranger, _ := tls.X509KeyPair(strangerPEM, strangerKey)
	other, err := pki.LoadOrCreateCA(filepath.Join(dir, "other.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "other-keys")}, "other")
	if err != nil {
		t.Fatal(err)
	}
	_, foreignPEM, foreignKey, err := other.NewDeviceKey("panel") // a known name, another CA
	if err != nil {
		t.Fatal(err)
	}
	foreign, _ := tls.X509KeyPair(foreignPEM, foreignKey)

	for name, c := range map[string]tls.Certificate{"unregistered": stranger, "another CA": foreign, "revoked": testCerts["gone"]} {
		// Sent whatever CAs the listener asks for: a client's own choice
		// would keep a foreign certificate back and connect without one.
		cl := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: s.CA.Pool(), MinVersion: tls.VersionTLS13,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c, nil }}}}
		if r, err := cl.Get(srv.URL + "/v1/state"); err == nil {
			r.Body.Close()
			t.Errorf("%s certificate connected: %d", name, r.StatusCode)
		}
	}
	if n := ran.Load(); n != 0 {
		t.Errorf("the handler ran %d times for refused certificates", n)
	}
	// The known device still connects on the same listener.
	if r, err := clientFor(s, "panel").Get(srv.URL + "/v1/state"); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("paired device: %v %v", r, err)
	}
}

// The dashboard answers only for its own loopback address (and localhost,
// which it sends to 127.0.0.1): any other Host, as a DNS-rebinding page
// would send, is refused before the cookie is looked at.
func TestDashboardAnswersItsLoopbackHostOnly(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	cookie := webCookie
	for _, host := range []string{"0.0.0.0:7340", "192.0.2.10:7340", "127.0.0.1:7341", "127.0.0.1", "localhost.example:7340",
		"[::1]:7340", "127.0.0.2:7340", "evil.example"} {
		for _, path := range []string{"/", "/v1/state", "/login?code=x", "/admin/v1/diagnostics", "/mcp"} {
			if c := do(h, "GET", path, "", map[string]string{"Host": host, "Cookie": cookie}).Code; c != http.StatusMisdirectedRequest {
				t.Errorf("GET %s on host %s: %d, want 421", path, host, c)
			}
		}
	}
	// localhost is the same dashboard: its pages go to 127.0.0.1, where the
	// cookie belongs; its API answers in place.
	w := do(h, "GET", "/settings?x=1", "", map[string]string{"Host": "localhost:7340"})
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "http://127.0.0.1:7340/settings?x=1" {
		t.Errorf("localhost page: %d %q", w.Code, w.Header().Get("Location"))
	}
	if c := do(h, "GET", "/v1/state", "", map[string]string{"Host": "localhost:7340", "Cookie": cookie}).Code; c != http.StatusOK {
		t.Errorf("localhost API: %d", c)
	}
	if c := do(h, "POST", "/settings", "", map[string]string{"Host": "localhost:7340"}).Code; c == http.StatusTemporaryRedirect {
		t.Errorf("localhost POST redirected")
	}
}

// login trades a one-time code for a session the way the login page does
// (POST /session), and gives the cookie's "name=value" and the page key.
func login(t *testing.T, s *Server, h http.Handler, next string) (cookie, key string, w *httptest.ResponseRecorder) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": handlersOf(s).logins.Issue(), "next": next})
	w = do(h, "POST", "/session", string(body), map[string]string{"Origin": "http://127.0.0.1:7340"})
	var ans struct{ Key, Next string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ans) != nil || len(ans.Key) < 32 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	set := w.Header().Values("Set-Cookie")
	if len(set) != 1 {
		t.Fatalf("Set-Cookie: %q", set)
	}
	cookie, _, _ = strings.Cut(set[0], ";")
	return cookie, ans.Key, w
}

// The session cookie: one per login, named for the dashboard's port, for
// the whole dashboard, for as long as a session may stay unused, out of
// reach of scripts and of other sites; no Secure flag, as the dashboard is
// plain HTTP on loopback. The login page itself sets nothing.
func TestSessionCookieFlagsAndExpiry(t *testing.T) {
	s, _ := newTestServer()
	s.Static = fstest.MapFS{"settings.html": {Data: []byte("deck")}}
	h := s.LocalHandler()
	// The link's own answer is the app, which sends the code on; it sets
	// nothing and spends nothing.
	code := handlersOf(s).logins.Issue()
	if w := do(h, "GET", "/login?code="+code+"&next=/settings", "", nil); w.Code != http.StatusOK ||
		w.Body.String() != "deck" || len(w.Header().Values("Set-Cookie")) != 0 {
		t.Errorf("the login link: %d %q %q", w.Code, w.Body, w.Header().Values("Set-Cookie"))
	}
	if w := do(h, "POST", "/session", `{"code":"`+code+`"}`, map[string]string{"Origin": "http://127.0.0.1:7340"}); w.Code != http.StatusOK {
		t.Errorf("the code after the link's page was served: %d", w.Code)
	}
	cookie, _, w := login(t, s, h, "/settings")
	name, value, _ := strings.Cut(cookie, "=")
	if name != "agentsterm_session_7340" || len(value) != 64 || value == "websession" {
		t.Errorf("cookie %q", cookie)
	}
	if got, want := w.Header().Get("Set-Cookie"), cookie+"; Path=/; Max-Age=604800; HttpOnly; SameSite=Strict"; got != want {
		t.Errorf("Set-Cookie: %q, want %q", got, want)
	}
	if !strings.Contains(w.Body.String(), `"next":"/settings"`) {
		t.Errorf("login answer: %s", w.Body)
	}
	if _, _, w := login(t, s, h, "//evil.example/x"); !strings.Contains(w.Body.String(), `"next":"/"`) {
		t.Errorf("login next off the dashboard: %s", w.Body)
	}

	// An expired code starts nothing, and is gone after.
	old := handlersOf(s).logins.IssueFor(-time.Second)
	for i := 0; i < 2; i++ {
		w := do(h, "POST", "/session", `{"code":"`+old+`"}`, map[string]string{"Origin": "http://127.0.0.1:7340"})
		if w.Code != http.StatusUnauthorized || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("expired code, try %d: %d %q", i, w.Code, w.Header().Get("Set-Cookie"))
		}
	}
	if c := do(h, "POST", "/session", `{}`, map[string]string{"Origin": "http://127.0.0.1:7340"}).Code; c != http.StatusUnauthorized {
		t.Errorf("no code: %d", c)
	}
	// A login is a POST from the dashboard's own page.
	code = handlersOf(s).logins.Issue()
	for _, hdr := range []map[string]string{nil, {"Origin": "http://127.0.0.1:3000"}, {"Origin": "https://evil.example"}} {
		if w := do(h, "POST", "/session", `{"code":"`+code+`"}`, hdr); w.Code != http.StatusForbidden || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("login with headers %v: %d", hdr, w.Code)
		}
	}
	if c := do(h, "GET", "/session", "", nil).Code; c != http.StatusMethodNotAllowed {
		t.Errorf("GET /session: %d", c)
	}
	// The API wants the session's own value; an empty one matches nothing.
	for _, v := range []string{"websessio", "websession2", "WEBSESSION", ""} {
		if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": "agentsterm_session_7340=" + v}).Code; c != http.StatusUnauthorized {
			t.Errorf("cookie %q: %d", v, c)
		}
	}
	for _, other := range []string{"other=websession", "agentsterm_session=websession", "agentsterm_session_7341=websession"} {
		if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": other}).Code; c != http.StatusUnauthorized {
			t.Errorf("another cookie's name, %s: %d", other, c)
		}
	}
	s.WebSessions = nil
	if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": webCookie}).Code; c != http.StatusUnauthorized {
		t.Errorf("no sessions kept: %d", c)
	}
}

// S-02: a browser sends the dashboard's cookie to every port of 127.0.0.1,
// so another program listening there holds it. The cookie alone opens
// nothing: every API call also needs the page key, which only the
// dashboard's own origin can read. A program that got the cookie can set
// Host and Origin as it likes; it still has no key.
func TestCookieAloneOpensNothing(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	cookie, key, _ := login(t, s, h, "/")
	own := map[string]string{"Cookie": cookie, "X-Deck-Key": key, "Origin": "http://127.0.0.1:7340"}
	if c := do(h, "GET", "/v1/state", "", own).Code; c != http.StatusOK {
		t.Fatalf("the page itself: %d", c)
	}
	stolen := map[string]string{"Cookie": cookie, "X-Deck-Key": "", "Origin": "http://127.0.0.1:7340", "Host": "127.0.0.1:7340"}
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/v1/state", ""}, {"GET", "/v1/events", ""}, {"GET", "/admin/v1/system", ""}, {"GET", "/admin/v1/events", ""},
		{"POST", "/v1/agents", `{"dir":"/made/up"}`}, {"POST", "/admin/v1/mcp/tokens", `{"name":"x","scope":"admin"}`},
		{"POST", "/session/ticket", ""}, {"POST", "/session/end-all", ""}, {"POST", "/session/logout", ""},
		{"GET", "/v1/events?ticket=guess", ""},
	} {
		if w := do(h, c.method, c.path, c.body, stolen); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with the cookie alone: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	for _, bad := range []string{"x", key[:63], key + "0", strings.ToUpper(key), webKey} {
		stolen["X-Deck-Key"] = bad
		if c := do(h, "GET", "/v1/state", "", stolen).Code; c != http.StatusUnauthorized {
			t.Errorf("key %q: %d", bad, c)
		}
	}
	// Another session's key doesn't fit this cookie.
	_, key2, _ := login(t, s, h, "/")
	stolen["X-Deck-Key"] = key2
	if c := do(h, "GET", "/v1/state", "", stolen).Code; c != http.StatusUnauthorized {
		t.Errorf("another session's key: %d", c)
	}
	// A read with another origin's Origin header is refused too.
	own["Origin"] = "http://127.0.0.1:3000"
	if c := do(h, "GET", "/v1/state", "", own).Code; c != http.StatusForbidden {
		t.Errorf("a read from another port's page: %d", c)
	}
}

// Each login is a session of its own; a logout ends one, "end all" every
// one, and the old value is worth nothing after.
func TestSessionsRotateAndEnd(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	hdr := func(cookie, key string) map[string]string {
		return map[string]string{"Cookie": cookie, "X-Deck-Key": key, "Origin": "http://127.0.0.1:7340"}
	}
	c1, k1, _ := login(t, s, h, "/")
	c2, k2, _ := login(t, s, h, "/")
	c3, k3, _ := login(t, s, h, "/")
	if c1 == c2 || k1 == k2 || c2 == c3 {
		t.Fatal("two logins share a session")
	}
	state := func(cookie, key string) int { return do(h, "GET", "/v1/state", "", hdr(cookie, key)).Code }
	if state(c1, k1) != 200 || state(c2, k2) != 200 || state(c3, k3) != 200 {
		t.Fatal("a fresh session doesn't work")
	}
	// (The logout finds its own session behind a cookie another port set.)
	w := do(h, "POST", "/session/logout", "", hdr("agentsterm_session_7340=tossed; "+c1, k1))
	if w.Code != http.StatusNoContent || !strings.Contains(w.Header().Get("Set-Cookie"), "agentsterm_session_7340=; Path=/; Max-Age=0") {
		t.Fatalf("logout: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if state(c1, k1) != 401 || state(c2, k2) != 200 {
		t.Fatalf("after one logout: %d %d", state(c1, k1), state(c2, k2))
	}
	// An event stream opens with a ticket: once, for its own session.
	ticket := func(cookie, key string) string {
		var a struct{ Ticket string }
		w := do(h, "POST", "/session/ticket", "", hdr(cookie, key))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || a.Ticket == "" {
			t.Fatalf("ticket: %d %s", w.Code, w.Body)
		}
		return a.Ticket
	}
	// stream opens an event stream for a moment and gives its status.
	stream := func(path string, hdr map[string]string) int {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		r := httptest.NewRequest("GET", path, nil).WithContext(ctx)
		r.Host = "127.0.0.1:7340"
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	withTicket := func(cookie, tk string) int {
		return stream("/v1/events?ticket="+tk, map[string]string{"Cookie": cookie})
	}
	if c := stream("/v1/events", hdr(c2, k2)); c != 200 {
		t.Fatalf("the stream with the key: %d", c)
	}
	if c := stream("/v1/events", map[string]string{"Cookie": c2}); c != 401 {
		t.Errorf("the stream with the cookie alone: %d", c)
	}
	tk := ticket(c2, k2)
	if c := withTicket(c3, tk); c != 401 {
		t.Errorf("a ticket with another session's cookie: %d", c)
	}
	if c := withTicket(c2, tk); c != 401 {
		t.Errorf("a ticket another session tried already is spent: %d", c)
	}
	tk = ticket(c2, k2)
	if a, b := withTicket(c2, tk), withTicket(c2, tk); a != 200 || b != 401 {
		t.Errorf("a ticket: first %d, again %d", a, b)
	}
	// The settings stream takes a ticket too. This server has no management
	// API: its 404 comes after the session check, which a spent ticket fails.
	tk = ticket(c2, k2)
	if a, b := stream("/admin/v1/events?ticket="+tk, map[string]string{"Cookie": c2}), stream("/admin/v1/events?ticket="+tk, map[string]string{"Cookie": c2}); a != 404 || b != 401 {
		t.Errorf("a ticket on the settings stream: first %d, again %d", a, b)
	}
	// A ticket opens an event stream and nothing else.
	for _, c := range []struct{ method, path string }{{"GET", "/v1/state"}, {"GET", "/admin/v1/system"}, {"POST", "/v1/order"}, {"POST", "/v1/events"},
		{"GET", "/v1/agents/k3f9a2/events"}, {"GET", "/v1/events/"}, {"GET", "/admin/v1/jobs/events"}, {"GET", "/v1/x/admin/v1/events"}} {
		hdr := map[string]string{"Cookie": c2, "X-Deck-Key": "", "Origin": "http://127.0.0.1:7340"}
		if w := do(h, c.method, c.path+"?ticket="+ticket(c2, k2), `{}`, hdr); w.Code != 401 {
			t.Errorf("a ticket on %s %s: %d", c.method, c.path, w.Code)
		}
	}
	// A cookie of the session's name that another port of 127.0.0.1 set
	// (with a longer Path, so the browser sends it first) is passed over:
	// reads, writes, tickets and streams go on with the real one after it.
	tossed := "agentsterm_session_7340=tossed; agentsterm_session_7340=tossed2; "
	if c := state(tossed+c2, k2); c != 200 {
		t.Fatalf("a read with tossed cookies first: %d", c)
	}
	if c := do(h, "POST", "/v1/order", `{"ids":[]}`, hdr(tossed+c2, k2)).Code; c == 401 || c == 403 {
		t.Errorf("a write with tossed cookies first: %d", c)
	}
	if a, b := withTicket(tossed+c2, ticket(tossed+c2, k2)), state(tossed+c3, k2); a != 200 || b != 401 {
		t.Errorf("with tossed cookies first: a stream by ticket %d, another session's key %d", a, b)
	}
	if c := state(tossed, k2); c != 401 {
		t.Errorf("tossed cookies alone: %d", c)
	}

	// A browser that logs in again gets a new session, and its old one ends.
	body, _ := json.Marshal(map[string]string{"code": handlersOf(s).logins.Issue()})
	w = do(h, "POST", "/session", string(body), map[string]string{"Cookie": tossed + c3, "X-Deck-Key": "", "Origin": "http://127.0.0.1:7340"})
	var again struct{ Key string }
	c5, _, _ := strings.Cut(w.Header().Get("Set-Cookie"), ";")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &again) != nil || c5 == c3 || again.Key == k3 {
		t.Fatalf("a second login: %d %s", w.Code, w.Body)
	}
	if state(c3, k3) != 401 || state(c5, again.Key) != 200 || state(tossed+c5, again.Key) != 200 || state(c2, k2) != 200 {
		t.Fatalf("after a second login: old %d, new %d, another browser's %d", state(c3, k3), state(c5, again.Key), state(c2, k2))
	}
	// A wrong code ends nothing.
	if w := do(h, "POST", "/session", `{"code":"wrong"}`, map[string]string{"Cookie": c2, "X-Deck-Key": "", "Origin": "http://127.0.0.1:7340"}); w.Code != 401 || state(c2, k2) != 200 {
		t.Fatalf("a wrong code: %d, the session after it %d", w.Code, state(c2, k2))
	}
	// End all: from the dashboard, or from the unix socket (agentctl web --end-sessions).
	if w := do(h, "POST", "/session/end-all", "", hdr(c2, k2)); w.Code != 200 || !strings.Contains(w.Body.String(), `"ended":3`) {
		t.Fatalf("end all: %d %s", w.Code, w.Body) // c2, c3 and the test server's own
	}
	if state(c2, k2) != 401 || state(c5, again.Key) != 401 {
		t.Fatal("a session outlived end-all")
	}
	c4, k4, _ := login(t, s, h, "/")
	if w := do(s.UnixHandler(nil), "POST", "/local/web-sessions/end", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"ended":1`) {
		t.Fatalf("end from the socket: %d %s", w.Code, w.Body)
	}
	if state(c4, k4) != 401 {
		t.Fatal("a session outlived the socket's end")
	}
	// What was done is in the audit log, once each; what was refused (a wrong
	// code, a cookie without its key) and the tickets are not.
	got := map[string]int{}
	for _, e := range auditLines(t, s) {
		if strings.Contains(e.Action, "session") {
			got[e.Device+" "+e.Action+" "+strconv.Itoa(e.Status)]++
		}
	}
	want := map[string]int{"web POST /session 200": 5, "web POST /session/logout 204": 1, "web POST /session/end-all 200": 1, "local web-sessions end 200": 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("audit: %v, want %v", got, want)
	}
}

// The unix socket is this user's only, and ServeUnix stops with its context.
func TestUnixSocketIsThisUsersOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes don't limit who connects on Windows")
	}
	dir, err := os.MkdirTemp("", "u") // short: a socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- httpserver.ServeUnix(ctx, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	}()
	var fi os.FileInfo
	for i := 0; i < 200; i++ {
		if fi, err = os.Stat(path); err == nil && fi.Mode().Perm() == 0o600 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket: %v %v", fi, err)
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ServeUnix after its context ended: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ServeUnix didn't stop")
	}
}
