package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// A wrong pairing code is answered after 300 ms, with 401, and spends nothing.
func TestWrongPairingCodeIsSlow(t *testing.T) {
	s, _ := newTestServer()
	h := s.DeviceHandler()
	if err := s.Devices.NewPairingCode("phone", devices.View, "good-code"); err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	csr, _ := json.Marshal(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})))
	body := func(code string) string {
		c, _ := json.Marshal(code)
		return `{"code":` + string(c) + `,"csr":` + string(csr) + `}`
	}
	for _, code := range []string{"wrong", "", "good-cod", "good-code "} {
		t0 := time.Now()
		w := do(h, "POST", "/v1/pair", body(code), nil)
		if d := time.Since(t0); w.Code != 401 || d < 300*time.Millisecond {
			t.Errorf("wrong code %q: status %d after %v, want 401 after 300 ms or more", code, w.Code, d)
		}
	}
	if w := do(h, "POST", "/v1/pair", body("good-code"), nil); w.Code != 200 {
		t.Errorf("the good code after wrong guesses: %d", w.Code)
	}
}
