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
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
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
	cookie := httpserver.SessionCookie + "=websession"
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

// The session cookie: set once per one-time code, for the whole dashboard,
// 30 days, out of reach of scripts and of other sites; no Secure flag, as
// the dashboard is plain HTTP on loopback.
func TestSessionCookieFlagsAndExpiry(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	w := do(h, "GET", "/login?code="+handlersOf(s).logins.Issue()+"&next=/settings", "", nil)
	if got, want := w.Header().Values("Set-Cookie"), []string{"agentsterm_session=websession; Path=/; Max-Age=2592000; HttpOnly; SameSite=Strict"}; len(got) != 1 || got[0] != want[0] {
		t.Errorf("Set-Cookie: %q, want %q", got, want)
	}
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings" {
		t.Errorf("login: %d to %q", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/login?code="+handlersOf(s).logins.Issue()+"&next=//evil.example/x", "", nil); w.Header().Get("Location") != "/" {
		t.Errorf("login next off the dashboard: %q", w.Header().Get("Location"))
	}

	// An expired code sets nothing, and is gone after.
	old := handlersOf(s).logins.IssueFor(-time.Second)
	for i := 0; i < 2; i++ {
		w := do(h, "GET", "/login?code="+old, "", nil)
		if w.Code != http.StatusUnauthorized || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("expired code, try %d: %d %q", i, w.Code, w.Header().Get("Set-Cookie"))
		}
	}
	if c := do(h, "GET", "/login", "", nil).Code; c != http.StatusUnauthorized {
		t.Errorf("no code: %d", c)
	}
	// The API wants the session's own value; an empty session matches nothing.
	for _, v := range []string{"websessio", "websession2", "WEBSESSION", ""} {
		if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": httpserver.SessionCookie + "=" + v}).Code; c != http.StatusUnauthorized {
			t.Errorf("cookie %q: %d", v, c)
		}
	}
	if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": "other=websession"}).Code; c != http.StatusUnauthorized {
		t.Errorf("another cookie's name: %d", c)
	}
	s.WebSession = ""
	if c := do(h, "GET", "/v1/state", "", map[string]string{"Cookie": httpserver.SessionCookie + "="}).Code; c != http.StatusUnauthorized {
		t.Errorf("empty session, empty cookie: %d", c)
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
