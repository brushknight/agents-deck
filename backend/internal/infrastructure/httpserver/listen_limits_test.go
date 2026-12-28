package httpserver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeConn struct {
	net.Conn
	addr   net.Addr
	closed atomic.Bool
}

func (c *fakeConn) RemoteAddr() net.Addr { return c.addr }
func (c *fakeConn) Close() error         { c.closed.Store(true); return nil }

type fakeListener struct{ ch chan net.Conn }

func (l fakeListener) Accept() (net.Conn, error) { return <-l.ch, nil }
func (l fakeListener) Close() error              { return nil }
func (l fakeListener) Addr() net.Addr            { return &net.TCPAddr{} }

func from(ip string, port int) *fakeConn {
	return &fakeConn{addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: port}}
}

func accept(t *testing.T, l fakeListener, lim net.Listener, c *fakeConn) net.Conn {
	t.Helper()
	l.ch <- c
	got, err := lim.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Past the per-source share, the oldest connection of that source without
// a certificate is closed to make room; the new one is never refused.
func TestNetworkListenerCapsConnectionsPerSource(t *testing.T) {
	l := fakeListener{ch: make(chan net.Conn, 1)}
	lim := limitConns(l, 10, 2)
	a, b := from("192.0.2.7", 1), from("192.0.2.7", 2)
	other := from("192.0.2.8", 1)
	accept(t, l, lim, a)
	accept(t, l, lim, other)
	accept(t, l, lim, b)
	c := from("192.0.2.7", 3)
	accept(t, l, lim, c)
	if !a.closed.Load() || b.closed.Load() || c.closed.Load() || other.closed.Load() {
		t.Fatalf("closed: oldest %v, b %v, new %v, other source %v (want only the oldest of 192.0.2.7)", a.closed.Load(), b.closed.Load(), c.closed.Load(), other.closed.Load())
	}
}

// Was the review's proof (#418): 8 sources x 64 stalled handshakes filled
// the 512 and every new connection was closed at accept, a paired
// device's too. Now the oldest connection without a certificate makes
// room, and a connection whose request came with a verified certificate
// no longer counts, so a flood never pushes it out.
func TestADeviceGetsInUnderAFlood(t *testing.T) {
	l := fakeListener{ch: make(chan net.Conn, 1)}
	lim := limitConns(l, NetMaxConns, NetMaxConnsPerSource)
	var flood []*fakeConn
	for s := 0; s < NetMaxConns/NetMaxConnsPerSource; s++ {
		for i := 0; i < NetMaxConnsPerSource; i++ {
			c := from(fmt.Sprintf("192.0.2.%d", 10+s), 40000+i)
			accept(t, l, lim, c)
			flood = append(flood, c)
		}
	}
	device := from("192.0.2.200", 50000)
	dc := accept(t, l, lim, device)
	if device.closed.Load() {
		t.Fatal("a paired device's new connection was closed at accept")
	}
	if !flood[0].closed.Load() {
		t.Fatal("the oldest stalled connection wasn't closed to make room")
	}
	verified(dc) // its first request came with a verified certificate
	for i := 0; i < 2*NetMaxConns; i++ {
		accept(t, l, lim, from(fmt.Sprintf("192.0.2.%d", 10+i%8), 60000+i))
	}
	if device.closed.Load() {
		t.Fatal("a verified device's connection was pushed out by the flood")
	}
	cl := lim.(*connLimit)
	cl.mu.Lock()
	n := cl.unverified.Len()
	cl.mu.Unlock()
	if n > NetMaxConns {
		t.Fatalf("%d connections without a certificate counted, cap %d", n, NetMaxConns)
	}
	// A verified request through the handler marks its connection.
	dev2 := from("192.0.2.201", 1)
	c2 := accept(t, l, lim, dev2)
	tc := tls.Server(c2, &tls.Config{})
	h := anonLimits(http.NotFoundHandler())
	r := httptest.NewRequest("GET", "/v1/state", nil)
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
	r = r.WithContext(DeviceConnContext(r.Context(), tc))
	h.ServeHTTP(httptest.NewRecorder(), r)
	if !c2.(*limitedConn).done.Load() {
		t.Fatal("a request with a verified certificate didn't take its connection out of the count")
	}
}

func TestConnSource(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7:4000":                   "192.0.2.7",
		"[::ffff:192.0.2.7]:4000":          "192.0.2.7",
		"[2001:db8:1:2:aaaa::1]:4000":      "2001:db8:1:2::/64",
		"[2001:db8:1:2:bbbb::9%eth0]:4000": "2001:db8:1:2::/64",
	} {
		a, err := net.ResolveTCPAddr("tcp", in)
		if err != nil {
			t.Fatal(err)
		}
		if got := connSource(a); got != want {
			t.Errorf("connSource(%s) = %s, want %s", in, got, want)
		}
	}
}

// A request without a certificate gets a body limit (and deadlines); one
// made with a device's certificate doesn't.
func TestAnonRequestsAreLimited(t *testing.T) {
	old := NetAnonBody
	NetAnonBody = 1024
	t.Cleanup(func() { NetAnonBody = old })
	h := anonLimits(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		}
	}))
	big := bytes.Repeat([]byte("x"), 4096)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/v1/pair", bytes.NewReader(big))
	r.TLS = &tls.ConnectionState{}
	h.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "too large") {
		t.Fatalf("a 4 KiB body without a certificate: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/v1/whatever", bytes.NewReader(big))
	r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("a device's body was limited: %d %s", w.Code, w.Body)
	}
}

func TestNetworkListenerLimits(t *testing.T) {
	srv := deviceServer("127.0.0.1:0", &tls.Config{}, http.NotFoundHandler())
	if srv.MaxHeaderBytes != 16<<10 || srv.HTTP2 == nil || srv.HTTP2.MaxConcurrentStreams != 100 || srv.ReadHeaderTimeout == 0 {
		t.Fatalf("limits: headers %d, http2 %+v, header timeout %v", srv.MaxHeaderBytes, srv.HTTP2, srv.ReadHeaderTimeout)
	}
}
