package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The dashboard's check before a join is as strict as the join: a host
// whose listener answers with a certificate its CA signed but that isn't a
// server certificate (a device's) is refused by both, with the same words.
func TestCheckAsStrictAsJoin(t *testing.T) {
	host, attic := sealedNamed(t, "studio"), sealedNamed(t, "attic")
	_, certPEM, keyPEM, err := host.CA.NewDeviceKey("phone")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(caAnswer{Name: "studio", CA: string(host.CA.PEM)})
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{leaf}}
	ts.StartTLS()
	defer ts.Close()
	addr := ts.Listener.Addr().String()
	code := "MADEUPSECRET-" + caShort(host.CA.Cert.Raw)

	_, checkErr := attic.Check(context.Background(), addr, code)
	_, joinErr := attic.Join(context.Background(), addr, code)
	for what, err := range map[string]error{"check": checkErr, "join": joinErr} {
		if err == nil || !strings.Contains(err.Error(), "isn't a server certificate") || !strings.Contains(err.Error(), "don't join it") {
			t.Errorf("%s: %v", what, err)
		}
	}
}
