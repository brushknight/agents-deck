package node

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// garage removes studio: from then on every request on studio's open
// connection gets 403, the heartbeat included. studio's heartbeat fails,
// but its sync calls (index, outbox, feed) get answers (403s), and each
// counts as proof of life: garage should go out of reach, and doesn't.
func TestRefusingPeerGoesOutOfReach(t *testing.T) {
	fastLink(t, 100*time.Millisecond)
	studio := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	dir := t.TempDir()
	cert, err := garage.CA.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var refuse atomic.Bool
	var syncs atomic.Int32
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() {
			if r.URL.Path != "/node/v1/hello" {
				syncs.Add(1)
			}
			http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/node/v1/hello":
			_ = json.NewEncoder(w).Encode(Hello{Name: "garage", Version: "test", Fingerprint: garage.CA.Fingerprint()})
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	_, certPEM, keyPEM, err := garage.CA.NewDeviceKey("studio")
	if err != nil {
		t.Fatal(err)
	}
	if err := studio.put(Machine{Name: "garage", Address: ts.Listener.Addr().String(), CA: string(garage.CA.PEM),
		CAFingerprint: garage.CA.Fingerprint(), Cert: string(certPEM), Key: string(keyPEM)}); err != nil {
		t.Fatal(err)
	}
	var gen atomic.Int32
	studio.LocalAgents = func() []model.Agent {
		return []model.Agent{{ID: "k3f9a2", Title: "t" + string(rune('a'+gen.Load()%20))}}
	}
	runLink(t, studio)
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) && !studio.reachable("garage") {
		time.Sleep(10 * time.Millisecond)
	}
	if !studio.reachable("garage") {
		t.Fatal("garage never reachable")
	}
	refuse.Store(true)
	gen.Add(1)
	studio.ReindexLocal() // one agent change while garage refuses: it stays unacked
	time.Sleep(10 * AwayAfter)
	t.Logf("sync calls answered 403 in %v: %d; reachable: %v", 10*AwayAfter, syncs.Load(), studio.reachable("garage"))
	if studio.reachable("garage") {
		t.Errorf("garage refuses every call, its heartbeat included, and still shows reachable")
	}
}
