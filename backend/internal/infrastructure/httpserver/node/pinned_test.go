package node

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// serveWith runs an HTTPS server that answers with cert.
func serveWith(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts.URL
}

// A machine's listener certificate passes the pin; a client certificate
// from the same CA (a board's, a phone's, another machine's node
// certificate) does not, though the CA signed it.
func TestPinnedWantsAServerCertificate(t *testing.T) {
	dir := t.TempDir()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "studio")
	if err != nil {
		t.Fatal(err)
	}
	server, err := ca.ServerCert(filepath.Join(dir, "server-cert.pem"), filepath.Join(dir, "server-key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, devPEM, err := ca.SignDevice("panel", &key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	device, err := tls.X509KeyPair(devPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
	if err != nil {
		t.Fatal(err)
	}

	c := Pinned(ca.Cert, nil)
	if resp, err := c.Get(serveWith(t, server)); err != nil {
		t.Fatalf("the machine's own listener certificate: %v", err)
	} else {
		resp.Body.Close()
	}
	_, err = c.Get(serveWith(t, device))
	if err == nil || !strings.Contains(err.Error(), "isn't a server certificate") {
		t.Fatalf("a device certificate answered as the machine: err = %v", err)
	}
}
