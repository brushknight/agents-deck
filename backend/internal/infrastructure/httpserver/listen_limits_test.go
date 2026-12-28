package httpserver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Past the per-source cap a new connection is closed at once; one that
// closes makes room again.
func TestNetworkListenerCapsConnectionsPerSource(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := limitConns(raw, 10, 2)
	defer l.Close()
	accepted := make(chan net.Conn, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	dial := func() net.Conn {
		t.Helper()
		c, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	closedByServer := func(c net.Conn) bool {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err := c.Read(make([]byte, 1))
		return err == io.EOF
	}
	dial()
	dial()
	a1, a2 := <-accepted, <-accepted
	third := dial()
	if !closedByServer(third) {
		t.Fatal("a third connection from one address stayed open (cap 2)")
	}
	a1.Close()
	dial()
	select {
	case c := <-accepted:
		c.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("no room after a connection closed")
	}
	a2.Close()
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
