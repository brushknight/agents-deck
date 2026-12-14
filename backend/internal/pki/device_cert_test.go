package pki

import (
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"
)

// A device certificate is a client certificate and nothing more: not a CA,
// not a server, no names of its own, and the name the deck gave it.
func TestDeviceCertificateIsOnlyAClientCertificate(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(filepath.Join(dir, "ca.pem"), FileKeystore{Dir: filepath.Join(dir, "keys")}, "test")
	if err != nil {
		t.Fatal(err)
	}
	c, _, _, err := ca.NewDeviceKey("desk-panel")
	if err != nil {
		t.Fatal(err)
	}
	if c.IsCA || c.KeyUsage != x509.KeyUsageDigitalSignature || len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("usage: isCA %v, key usage %d, extended %v", c.IsCA, c.KeyUsage, c.ExtKeyUsage)
	}
	if n := len(c.DNSNames) + len(c.IPAddresses) + len(c.URIs) + len(c.EmailAddresses); n != 0 || c.Subject.CommonName != "desk-panel" {
		t.Errorf("names: %d of its own, subject %q", n, c.Subject)
	}
	if got := c.NotAfter.Sub(c.NotBefore); got > DeviceCertLifetime+2*time.Hour {
		t.Errorf("good for %v, want %v", got, DeviceCertLifetime)
	}
	if _, err := c.Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
		t.Error("a device certificate passes as a server")
	}
}
