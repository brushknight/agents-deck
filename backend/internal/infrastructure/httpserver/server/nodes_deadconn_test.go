package server

import (
	"testing"
	"time"
)

// The kept-open connection to attic goes dead without closing (a Wi-Fi
// roam, a NAT that forgot it, a peer that vanished without a RST); new
// connections to the same address work. The link should come back.
func TestLinkRecoversFromADeadConnection(t *testing.T) {
	fast(t)
	a, b, _, rb, _ := pair(t)
	run(t, a)
	run(t, b)
	waitFor(t, "online", 3*time.Second, func() bool { return reachable(a, "attic") })
	// Freeze every connection open now; keep the listener pointer so pipes
	// hold rather than return, then serve the same address afresh.
	rb.mu.Lock()
	rb.held = true
	ln := rb.ln
	addr := rb.addr
	rb.mu.Unlock()
	ln.Close()
	fresh := &relay{to: b.addr}
	fresh.up(t, addr)
	t.Cleanup(fresh.down)
	time.Sleep(2 * time.Second) // well past AwayAfter (700 ms here)
	waitFor(t, "attic reachable on a new connection", 6*time.Second, func() bool { return reachable(a, "attic") })
}
