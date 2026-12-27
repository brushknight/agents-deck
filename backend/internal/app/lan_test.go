package app

import (
	"context"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mdns"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

func TestLANModes(t *testing.T) {
	off, on := false, true
	for _, c := range []struct {
		demo             bool
		addr             string
		setting          *bool
		browse, announce bool
	}{
		{false, ":7341", nil, true, true},            // the default: on the network, announced
		{false, "0.0.0.0:7341", &on, true, true},     // switched on
		{false, ":7341", &off, true, false},          // switched off: browse only
		{false, "192.0.2.10:7341", nil, true, true},  // one LAN address
		{true, ":7341", nil, false, false},           // demo: nothing
		{true, ":7341", &on, false, false},           // demo, even switched on
		{false, "127.0.0.1:7341", &on, false, false}, // local only
		{false, "[::1]:7341", nil, false, false},     // local only
		{false, "localhost:7341", nil, false, false}, // local only
		{false, "", nil, false, false},               // no device listener
		{false, "not an address", nil, false, false}, // unreadable
	} {
		b, a := lanModes(c.demo, c.addr, c.setting)
		if b != c.browse || a != c.announce {
			t.Errorf("lanModes(%v, %q, %v) = %v, %v; want %v, %v", c.demo, c.addr, c.setting, b, a, c.browse, c.announce)
		}
	}
	allow := lanAllow("192.0.2.10:7341")
	if !allow(netip.MustParseAddr("192.0.2.10")) || allow(netip.MustParseAddr("192.0.2.11")) {
		t.Error("a listener on one address announces others")
	}
	if lanAllow(":7341") != nil || lanAllow("0.0.0.0:7341") != nil {
		t.Error("a listener on every address doesn't announce them all")
	}
}

// startLAN on a LAN in memory: a deck announcing by default is found by
// another; one with "lanAnnounce": false, or not in a workspace and with no
// invite out, still asks but is never found; a demo deck or a local-only one
// starts nothing.
func TestStartLANAnnouncesOnlyWhenItShould(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	off := false
	for _, c := range []struct {
		name     string
		deps     NodeDeps
		jobs     int
		announce bool
		alone    bool // no member, no invite out
	}{
		{"default", NodeDeps{DeviceAddr: ":7341"}, 1, true, false},
		{"switched off", NodeDeps{DeviceAddr: ":7341", LANAnnounce: &off}, 1, false, false},
		{"not in a workspace", NodeDeps{DeviceAddr: ":7341"}, 1, false, true},
		{"demo", NodeDeps{Demo: true, DeviceAddr: ":7341"}, 0, false, false},
		{"local only", NodeDeps{DeviceAddr: "127.0.0.1:7341"}, 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "attic")
			if err != nil {
				t.Fatal(err)
			}
			n := &node.Manager{Name: "attic", CA: ca, Path: filepath.Join(dir, "machines.json")}
			if !c.alone {
				if _, _, err := n.Invite(); err != nil { // announcing needs a workspace or an invite out
					t.Fatal(err)
				}
			}
			lan := mdns.NewMemNet()
			deck := lan.Join(netip.MustParseAddr("192.0.2.5"))
			opened := false
			d := c.deps
			d.LANTransport = func() (mdns.Transport, error) { opened = true; return deck, nil }

			var r runner
			r.begin()
			startLAN(&r, n, d, "7341")
			if len(r.jobs) != c.jobs {
				t.Fatalf("%d jobs, want %d", len(r.jobs), c.jobs)
			}
			var mu sync.Mutex
			var heard []mdns.Instance
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				mdns.Run(ctx, lan.Join(netip.MustParseAddr("192.0.2.9")), mdns.Config{Self: mdns.Instance{Name: "studio", Port: 7341},
					Found: func(in mdns.Instance) { mu.Lock(); heard = append(heard, in); mu.Unlock() }, Logf: t.Logf})
				close(done)
			}()
			r.start()
			if c.announce {
				// Two announcements from attic heard (the second is its answer
				// to studio's question): poll rather than guess how long they take.
				for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					mu.Lock()
					n := 0
					for _, in := range heard {
						if in.Name == "attic" && in.TTL > 0 {
							n++
						}
					}
					mu.Unlock()
					if n >= 2 {
						break
					}
				}
			} else {
				time.Sleep(1500 * time.Millisecond) // both rounds, to see nothing comes
			}
			r.cancel()
			r.bg.Wait()
			cancel()
			<-done
			if c.jobs == 0 && opened {
				t.Fatal("opened the LAN sockets")
			}
			mu.Lock()
			defer mu.Unlock()
			found := false
			for _, in := range heard {
				if in.Name == "attic" && in.TTL > 0 {
					found = true
					if in.CA != ca.Fingerprint() || in.Port != 7341 {
						t.Fatalf("announced %+v", in)
					}
				}
			}
			if found != c.announce {
				t.Fatalf("announced = %v, want %v (heard %+v)", found, c.announce, heard)
			}
			if c.jobs > 0 && c.announce == false && deck.Sent() == 0 {
				t.Fatal("browse only, yet it never asked")
			}
		})
	}
}
