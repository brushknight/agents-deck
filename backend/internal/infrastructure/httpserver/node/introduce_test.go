package node

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

func testCA(t *testing.T, dir, name string) *pki.CA {
	t.Helper()
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, name+"-ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, name+"-keys")}, name)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

// An address given with an introduction that answers with a device's
// certificate from the member's CA (a board's, a phone's, another
// machine's node certificate) is not the member: the token never goes
// there, though the CA signed that certificate.
func TestTokenNeverGoesToADeviceCertificate(t *testing.T) {
	dir := t.TempDir()
	member := testCA(t, dir, "studio")
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, devPEM, err := member.SignDevice("panel", &key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	device, err := tls.X509KeyPair(devPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"name":"studio"}`))
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{device}}
	ts.StartTLS()
	defer ts.Close()

	m := &Manager{Name: "garage", CA: testCA(t, dir, "garage"), Path: filepath.Join(dir, "machines.json")}
	keyPEM, csrPEM, _ := newKeyAndCSR("garage")
	err = m.useToken(context.Background(), introToken{Name: "studio", CA: string(member.PEM),
		Addresses: []string{ts.Listener.Addr().String()}, Token: "made-up", Expires: time.Now().Add(time.Hour),
		By: "attic", Key: string(keyPEM), CSR: string(csrPEM)})
	if err == nil || !strings.Contains(err.Error(), "isn't a server certificate") {
		t.Fatalf("a device certificate passed for the member: %v", err)
	}
	var refused *refusedError
	if errors.As(err, &refused) {
		t.Fatal("a wrong host ended the introduction: the real member may still answer at another address")
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("%d requests reached the wrong host", n)
	}
}

// A record is taken only with its writer's signature: one signed by
// another CA, or changed after it was signed, is refused.
func TestMemberRecordNeedsItsWritersSignature(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Name: "studio", CA: testCA(t, dir, "studio"), Path: filepath.Join(dir, "machines.json")}
	other := &Manager{Name: "studio", CA: testCA(t, dir, "impostor"), Path: filepath.Join(dir, "other", "machines.json")}
	garage := testCA(t, dir, "garage")

	forged, err := other.record("garage", string(garage.PEM), nil, false) // "studio" wrote it, with another CA
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.takeMember(forged); !errors.Is(err, pki.ErrBadSignature) {
		t.Fatalf("a record signed by another CA: %v", err)
	}
	good, err := m.record("garage", string(garage.PEM), []string{"192.0.2.7:7341"}, false)
	if err != nil {
		t.Fatal(err)
	}
	changed := good
	changed.Addresses = []string{"192.0.2.66:7341"}
	if _, err := m.takeMember(changed); !errors.Is(err, pki.ErrBadSignature) {
		t.Fatalf("a record changed after it was signed: %v", err)
	}
	if ok, err := m.takeMember(good); !ok || err != nil {
		t.Fatalf("its own record: %v %v", ok, err)
	}
	// A writer this machine isn't linked with: skipped for now.
	unknown, _ := (&Manager{Name: "attic", CA: testCA(t, dir, "attic")}).record("garage", string(garage.PEM), nil, false)
	if _, err := m.takeMember(unknown); !errors.Is(err, errUnknownWriter) {
		t.Fatalf("an unknown writer: %v", err)
	}
}
