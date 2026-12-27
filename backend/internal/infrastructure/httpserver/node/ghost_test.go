package node

import (
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
)

// A machine removed while its loop is stuck in a dial doesn't come back as
// a ghost when that dial ends: 11 minutes later nothing asks about it, no
// away file is written, and the link keeps no state for it.
func TestNoGhostAfterARemoval(t *testing.T) {
	fastLink(t, 100*time.Millisecond)
	studio := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	var ahead atomic.Int64
	studio.SetClock(func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) })

	// garage's address takes the connection and never answers.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	dropAll := func() {
		mu.Lock()
		for _, c := range held {
			c.Close()
		}
		held = nil
		mu.Unlock()
	}
	t.Cleanup(func() { ln.Close(); dropAll() })
	_, certPEM, keyPEM, err := garage.CA.NewDeviceKey("studio")
	if err != nil {
		t.Fatal(err)
	}
	if err := studio.put(Machine{Name: "garage", Address: ln.Addr().String(), CA: string(garage.CA.PEM),
		CAFingerprint: garage.CA.Fingerprint(), Cert: string(certPEM), Key: string(keyPEM)}); err != nil {
		t.Fatal(err)
	}
	hub := notifier.New()
	told, stop := notifier.Subscribe(hub, notifier.Machines)
	defer stop()
	studio.SetNotifier(hub)
	runLink(t, studio)

	waitFor(t, "a dial stuck at garage", func() bool { mu.Lock(); defer mu.Unlock(); return len(held) > 0 })
	if err := studio.drop("garage"); err != nil {
		t.Fatal(err)
	}
	peers := func() int { studio.lmu.Lock(); defer studio.lmu.Unlock(); return len(studio.peers) }
	waitFor(t, "garage's loop dropped", func() bool { return peers() == 0 })
	dropAll() // the stuck dial ends now, after the removal
	// What still names garage after its loop went: a request it sent just
	// before, a call about it, the loop's last word.
	studio.Heard("garage")
	_ = studio.reachable("garage")
	studio.lmu.Lock()
	studio.peer("garage").lastOK = time.Time{}
	studio.lmu.Unlock()
	time.Sleep(10 * HeartbeatEvery)
	ahead.Store(int64(11 * time.Minute))
	studio.watch()
	time.Sleep(10 * WatchEvery)

	if n := peers(); n != 0 {
		t.Errorf("the link keeps %d machines", n)
	}
	if _, err := os.Stat(studio.awaySincePath("garage")); err == nil {
		t.Error("an away file for garage")
	}
	for {
		select {
		case e := <-told:
			if e.Kind == "machine.ask" {
				t.Fatalf("asked about %s", e.Machine)
			}
			continue
		default:
		}
		break
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("no %s in 10 s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
