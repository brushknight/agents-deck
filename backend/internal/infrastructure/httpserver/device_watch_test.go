package httpserver

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// A device cut off while a request is under way loses it within
// RecheckEvery: revoked, removed or given a lower scope, its stream ends
// and its connection closes, even when the handler never looks at the
// request's context. These handlers stand in for any long response on the
// network listener (GET /v1/events, a /node/v1 call that takes long).

// watchDeck is a network listener with Device in front of handlers that
// write a line every 50 ms until the connection fails, never reading the
// request's context.
type watchDeck struct {
	reg   *devices.Registry
	srv   *httptest.Server
	certs map[string]tls.Certificate
	x509  map[string]*x509.Certificate
	ca    *pki.CA
	deps  func() DeviceDeps
}

// newWatchDeck starts the listener; setup, if given, changes the server
// before it starts (HTTP/2, hooks).
func newWatchDeck(t *testing.T, setup ...func(*httptest.Server)) *watchDeck {
	t.Helper()
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "test")
	if err != nil {
		t.Fatal(err)
	}
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	wd := &watchDeck{reg: reg, certs: map[string]tls.Certificate{}, x509: map[string]*x509.Certificate{}, ca: ca}
	for name, scope := range map[string]access.Scope{"desk-panel": access.Act, "big-boss": access.Admin} {
		cert, certPEM, keyPEM, err := ca.NewDeviceKey(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := reg.AddNetwork(name, scope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw)); err != nil {
			t.Fatal(err)
		}
		wd.certs[name], _ = tls.X509KeyPair(certPEM, keyPEM)
		wd.x509[name] = cert
	}
	cert, certPEM, keyPEM, err := ca.NewDeviceKey("attic")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.AddNode("attic", access.Admin, pki.SerialHex(cert), pki.Fingerprint(cert.Raw), ""); err != nil {
		t.Fatal(err)
	}
	wd.certs["attic"], _ = tls.X509KeyPair(certPEM, keyPEM)
	wd.x509["attic"] = cert

	forever := func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		fmt.Fprintf(w, "HTTP/%d\n", r.ProtoMajor)
		for i := 0; ; i++ {
			if _, err := fmt.Fprintf(w, "line %d\n", i); err != nil {
				return
			}
			fl.Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}
	wd.deps = func() DeviceDeps {
		return DeviceDeps{Devices: reg,
			Need:    func(string, string) access.Scope { return access.View },
			Refused: func(devices.Device, string, string, access.Scope) {},
			Node:    func(w http.ResponseWriter, r *http.Request, d devices.Device, paired bool) { forever(w, r) },
			Audited: func(_ access.Caller, h http.Handler) http.Handler { return h }}
	}
	h := Device(http.HandlerFunc(forever), http.NotFoundHandler(), wd.deps)
	srvCert, err := ca.ServerCert(filepath.Join(dir, "srv.pem"), filepath.Join(dir, "srv.key"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	wd.srv = httptest.NewUnstartedServer(h)
	wd.srv.TLS = TLSConfig(srvCert, ca, func() *devices.Registry { return reg })
	wd.srv.Config.ConnContext = DeviceConnContext
	wd.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	for _, f := range setup {
		f(wd.srv)
	}
	wd.srv.StartTLS()
	t.Cleanup(wd.srv.Close)
	return wd
}

func (wd *watchDeck) client(name string) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: wd.ca.Pool(), MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{wd.certs[name]}}}}
}

// open starts a long response as name and reads its first line.
func (wd *watchDeck) open(t *testing.T, name, path string) *bufio.Reader {
	t.Helper()
	rd, _ := openOn(t, wd.client(name), wd.srv.URL+path)
	return rd
}

// openOn starts a long response with client c and reads its first line:
// the protocol the handler saw ("HTTP/1", "HTTP/2").
func openOn(t *testing.T, c *http.Client, url string) (*bufio.Reader, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d", url, resp.StatusCode)
	}
	rd := bufio.NewReader(resp.Body)
	first, err := rd.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return rd, strings.TrimSpace(first)
}

// endsWithin reads rd until it fails, and says how long that took (false:
// still going after limit).
func endsWithin(rd *bufio.Reader, limit time.Duration) (time.Duration, bool) {
	start := time.Now()
	end := make(chan struct{})
	go func() {
		for {
			if _, err := rd.ReadString('\n'); err != nil {
				close(end)
				return
			}
		}
	}()
	select {
	case <-end:
		return time.Since(start), true
	case <-time.After(limit):
		return 0, false
	}
}

// bound is how long a cut-off stream may go on: RecheckEvery and some slack
// for a loaded machine.
func bound() time.Duration { return RecheckEvery + 1500*time.Millisecond }

func TestCutOffDeviceLosesItsOpenResponse(t *testing.T) {
	for _, c := range []struct {
		name, device, path string
		cut                func(*devices.Registry) error
	}{
		{"revoked", "desk-panel", "/v1/events", func(r *devices.Registry) error { return r.Revoke("desk-panel") }},
		{"removed", "desk-panel", "/v1/events", func(r *devices.Registry) error { return r.Remove("desk-panel") }},
		{"scope down", "big-boss", "/v1/events", func(r *devices.Registry) error { return r.SetScope("big-boss", access.View) }},
		{"machine removed", "attic", "/node/v1/outbox", func(r *devices.Registry) error { return r.Remove("attic") }},
		{"machine revoked", "attic", "/node/v1/outbox", func(r *devices.Registry) error { return r.Revoke("attic") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			wd := newWatchDeck(t)
			rd := wd.open(t, c.device, c.path)
			if err := c.cut(wd.reg); err != nil {
				t.Fatal(err)
			}
			took, ok := endsWithin(rd, bound())
			if !ok {
				t.Fatalf("the response still runs %v after the device was %s", bound(), c.name)
			}
			t.Logf("ended after %v", took)
		})
	}
}

// A device given more scope, or another device cut off, keeps its stream.
func TestStreamGoesOnWhenItsDeviceStillCounts(t *testing.T) {
	wd := newWatchDeck(t)
	rd := wd.open(t, "desk-panel", "/v1/events")
	if err := wd.reg.SetScope("desk-panel", access.Admin); err != nil {
		t.Fatal(err)
	}
	if err := wd.reg.Revoke("big-boss"); err != nil {
		t.Fatal(err)
	}
	if _, ended := endsWithin(rd, bound()); ended {
		t.Fatal("the stream ended though its device still counts")
	}
}

// The network listener keeps each connection in its requests' context, so
// watch has a connection to close.
func TestDeviceListenerKeepsTheConnection(t *testing.T) {
	srv := deviceServer("127.0.0.1:0", &tls.Config{}, http.NotFoundHandler())
	if srv.ConnContext == nil {
		t.Fatal("the network listener has no ConnContext: a cut-off device's connection stays open")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if c, _ := srv.ConnContext(context.Background(), a).Value(connKey{}).(net.Conn); c != a {
		t.Fatal("ConnContext doesn't keep the connection")
	}
}

// On HTTP/2 the streams of one device share a connection: cut off, the
// device loses every stream on it, and the connection itself closes.
func TestCutOffDeviceLosesEveryStreamOnItsHTTP2Connection(t *testing.T) {
	var mu sync.Mutex
	var conns []net.Conn
	closed := make(chan net.Conn, 8)
	wd := newWatchDeck(t, func(s *httptest.Server) {
		s.EnableHTTP2 = true
		s.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			return DeviceConnContext(ctx, c)
		}
		s.Config.ConnState = func(c net.Conn, st http.ConnState) {
			if st == http.StateClosed {
				select {
				case closed <- c:
				default:
				}
			}
		}
	})
	c := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: wd.ca.Pool(),
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{wd.certs["desk-panel"]}}}}
	t.Cleanup(c.CloseIdleConnections)

	a, protoA := openOn(t, c, wd.srv.URL+"/v1/events")
	b, protoB := openOn(t, c, wd.srv.URL+"/v1/events")
	if protoA != "HTTP/2" || protoB != "HTTP/2" {
		t.Fatalf("the handler saw %s and %s, want HTTP/2 for both", protoA, protoB)
	}
	mu.Lock()
	n := len(conns)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("%d connections, want both streams on one", n)
	}

	if err := wd.reg.Revoke("desk-panel"); err != nil {
		t.Fatal(err)
	}
	ends := make(chan bool, 2)
	for _, rd := range []*bufio.Reader{a, b} {
		go func(rd *bufio.Reader) { _, ok := endsWithin(rd, bound()); ends <- ok }(rd)
	}
	for i := 0; i < 2; i++ {
		if !<-ends {
			t.Fatalf("a stream still runs %v after its device was revoked", bound())
		}
	}
	select {
	case got := <-closed:
		if got != conns[0] {
			t.Fatal("another connection closed, not the device's")
		}
	case <-time.After(bound()):
		t.Fatalf("the connection is still open %v after its device was revoked", bound())
	}
}

// request is a request as the network listener hands it on: made with
// name's verified certificate, with no connection in its context.
func (wd *watchDeck) request(name, path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "https://192.0.2.1"+path, nil)
	r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, VerifiedChains: [][]*x509.Certificate{{wd.x509[name]}}}
	return r
}

// A request that ends normally takes its watch with it: no goroutine stays
// behind, however many requests the device makes.
func TestWatchEndsWithTheRequest(t *testing.T) {
	wd := newWatchDeck(t)
	h := Device(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		http.NotFoundHandler(), wd.deps)
	before := runtime.NumGoroutine()
	const n = 200
	for i := 0; i < n; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, wd.request("desk-panel", "/v1/agents"))
		if w.Code != http.StatusNoContent {
			t.Fatalf("request %d: %d", i, w.Code)
		}
	}
	// Some slack for goroutines of the runtime or of earlier tests; a leak
	// leaves one per request.
	const slack = 10
	deadline := time.Now().Add(2 * time.Second)
	for {
		now := runtime.NumGoroutine()
		if now <= before+slack {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before %d requests, %d after: the watch outlives its request", before, n, now)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A cut ends the request's context, so a handler that waits on it stops,
// even when there is no connection to close.
func TestCutCancelsTheRequestContext(t *testing.T) {
	wd := newWatchDeck(t)
	started, seen, quit := make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(quit) })
	h := Device(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(seen)
		case <-quit:
		}
	}), http.NotFoundHandler(), wd.deps)
	go h.ServeHTTP(httptest.NewRecorder(), wd.request("desk-panel", "/v1/events"))
	<-started
	if err := wd.reg.Revoke("desk-panel"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	case <-time.After(bound()):
		t.Fatalf("the request's context is still live %v after its device was revoked", bound())
	}
}
