package server

import (
	"bufio"
	"crypto/tls"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net/http"
	"net/http/httptest"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/events"
)

// B12: an HTTP/2 event stream on the network listener stays open while it
// is quiet. A frame's write deadline used to stay set after the frame went
// out, and on HTTP/2 a deadline that passes resets the stream
// (INTERNAL_ERROR), so every stream ended the write wait after its last
// frame.
func TestHTTP2EventStreamStaysOpenWhileQuiet(t *testing.T) {
	const wait = 300 * time.Millisecond
	saved := events.SetWriteWait(wait)
	t.Cleanup(func() { events.SetWriteWait(saved) })

	s, _ := newTestServer()
	dir := t.TempDir()
	cert, err := s.CA.ServerCert(filepath.Join(dir, "srv.pem"), filepath.Join(dir, "srv.key"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(s.DeviceHandler())
	srv.EnableHTTP2 = true
	srv.TLS = s.TLSConfig(cert)
	srv.Config.ConnContext = httpserver.DeviceConnContext
	srv.StartTLS()
	t.Cleanup(srv.Close)
	c := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{RootCAs: s.CA.Pool(), MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{testCerts["panel"]}}}}
	t.Cleanup(c.CloseIdleConnections)

	resp, err := c.Get(srv.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %d, want HTTP/2 200", resp.Proto, resp.StatusCode)
	}
	lines := make(chan string, 64)
	failed := make(chan error, 1)
	go func() {
		rd := bufio.NewReader(resp.Body)
		for {
			l, err := rd.ReadString('\n')
			if err != nil {
				failed <- err
				return
			}
			lines <- strings.TrimSpace(l)
		}
	}()
	next := func(within time.Duration) string {
		deadline := time.After(within)
		for {
			select {
			case l := <-lines:
				if strings.HasPrefix(l, "event: ") {
					return l
				}
			case err := <-failed:
				t.Fatalf("the stream ended: %v", err)
			case <-deadline:
				t.Fatalf("no event within %v", within)
			}
		}
	}
	if e := next(5 * time.Second); e != "event: state" {
		t.Fatalf("first event %q", e)
	}
	// Quiet for several WriteWaits: the stream must still be open...
	select {
	case err := <-failed:
		t.Fatalf("a quiet HTTP/2 stream was reset: %v", err)
	case <-time.After(5 * wait):
	}
	// ...and still carry the next change.
	s.Store.Touch()
	if e := next(5 * time.Second); e != "event: state" {
		t.Fatalf("after a quiet spell: %q", e)
	}
	// Revoking the device still ends it within RecheckEvery.
	if err := s.Devices.Revoke("panel"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-failed:
	case <-time.After(httpserver.RecheckEvery + 1500*time.Millisecond):
		t.Fatal("the stream still runs after its device was revoked")
	}
}
