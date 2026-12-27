package node

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// slowPeer is garage, a machine whose feed takes longer than AwayAfter to
// take each batch; it answers the rest at once. studio is linked with it.
func slowPeer(t *testing.T, studio *Manager, batch time.Duration) (batches *atomic.Int32) {
	t.Helper()
	garage := sealedNamed(t, "garage")
	dir := t.TempDir()
	cert, err := garage.CA.ServerCert(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	batches = &atomic.Int32{}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/node/v1/hello":
			_ = json.NewEncoder(w).Encode(Hello{Name: "garage", Version: "test", Fingerprint: garage.CA.Fingerprint()})
		case "/node/v1/feed":
			var b struct {
				Epoch string `json:"epoch"`
				Seq   int64  `json:"seq"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &b)
			select {
			case <-time.After(batch):
			case <-r.Context().Done():
				return
			}
			batches.Add(1)
			fmt.Fprintf(w, `{"epoch":%q,"seq":%d}`, b.Epoch, b.Seq)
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
	return batches
}

// While a machine takes a long catch-up, a batch at a time, each batch
// slower than AwayAfter, it stays reachable: the heartbeat isn't held by
// the sync work.
func TestHeartbeatNotHeldByACatchUp(t *testing.T) {
	old := []time.Duration{HeartbeatEvery, AwayAfter, BackoffMin, BackoffMax, WatchEvery}
	HeartbeatEvery, AwayAfter, BackoffMin, BackoffMax, WatchEvery = 50*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond, 100*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { HeartbeatEvery, AwayAfter, BackoffMin, BackoffMax, WatchEvery = old[0], old[1], old[2], old[3], old[4] })
	studio := sealedNamed(t, "studio")
	batches := slowPeer(t, studio, 2*AwayAfter)
	var ops []feed.Op
	for i := range 3 * feed.BatchMax { // three batches
		ops = append(ops, feed.PutOp("project", fmt.Sprintf("p%d/name", i), "made-up"))
	}
	if err := studio.Feed.Do(ops...); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var run sync.WaitGroup
	run.Add(1)
	go func() { defer run.Done(); studio.Run(ctx) }()
	defer func() { cancel(); run.Wait() }()

	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) && !studio.reachable("garage") {
		time.Sleep(10 * time.Millisecond)
	}
	if !studio.reachable("garage") {
		t.Fatal("garage never reachable")
	}
	for time.Now().Before(end) && batches.Load() < 3 {
		if !studio.reachable("garage") {
			t.Fatalf("garage shown out of reach during the catch-up, after %d batches", batches.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if batches.Load() < 3 {
		t.Fatalf("only %d batches went", batches.Load())
	}
}
